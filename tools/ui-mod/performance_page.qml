// The packer distributes this list to the appropriate Control Center tabs.
QtObject {
	property list<Item> groups: [
		ColumnLayout {
			Layout.fillWidth: true
			enabled: root.scUiLoaded
			objectName: "EngineX_PerformanceRoll"
			spacing: scPage.scSpacing
			EntryBase.ListEntry {
				objectName: "EngineX_RollMode"
				text: root.scT("ROLL button")
				values: ["Original", "Shift layer"]
				currentValue: values[root.scRollShiftLayer ? 1 : 0]
				onSelected: function(index) {
					if ((index === 0 || index === 1) && !!index !== root.scRollShiftLayer)
						root.scCall("rollShiftLayer=" + index)
				}
			}
			Text {
				Layout.fillWidth: true
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: root.scRollShiftLayer && !root.scRollShiftLayerOn ? "#ffbe65" : "#c2ccd1"
				text: {
					if (!root.scRollShiftLayer) return root.scT("Choose Shift layer for vocal / drum Roll and AutoBuildUp without remapping pads.")
					if (root.scPerformanceMode !== "standard") return root.scT("Select Standard in Settings → Device → Performance.")
					if (!root.scRollShiftLayerOn) return root.scT("Enable Stems and DSP Guards in the web console. Then load a track with Stems.")
					return root.scT("Shift + ROLL toggles the layer. Hold pads for Roll or Shift + pads 5–8 for AutoBuildUp.")
				}
			}
			// The rows mirror the physical bank, left to right. These labels are
			// intentionally not buttons: previewing a layout never fires audio.
			ColumnLayout {
				Layout.fillWidth: true
				Layout.leftMargin: 24; Layout.rightMargin: 24
				spacing: 5
				Repeater {
					model: 3
					delegate: RowLayout {
						id: rollRow
						readonly property bool vox: index === 0
						readonly property bool buildUp: index === 2
						readonly property color accent: !root.scRollShiftLayerOn ? "#9aa5ae" : (vox ? "#e78cfc" : buildUp ? "#ffc877" : "#50ddd6")
						Layout.fillWidth: true
						spacing: 6
						Text {
							Layout.preferredWidth: 188
							font.pixelSize: 21; font.bold: true
							fontSizeMode: Text.HorizontalFit; minimumPixelSize: 17
							color: rollRow.accent
							text: rollRow.vox ? root.scT("Vocal Roll") : rollRow.buildUp ? root.scT("Shift: AutoBuildUp") : root.scT("Drum Roll")
						}
						Repeater {
							model: rollRow.buildUp ? ["4", "8", "16", "32"] : ["1/8", "1/4", "1/2", "1"]
							delegate: Rectangle {
								Layout.fillWidth: true; Layout.preferredWidth: 1
								Layout.preferredHeight: 43
								color: !root.scRollShiftLayerOn ? "#1c2023" : rollRow.vox ? "#2d1f33" : rollRow.buildUp ? "#392914" : "#112c2b"
								radius: 4
								Text {
									anchors.left: parent.left; anchors.leftMargin: 12
									anchors.verticalCenter: parent.verticalCenter
									text: (rollRow.vox ? 1 : 5) + index
									font.pixelSize: 17; color: rollRow.accent
								}
								Text {
									anchors.centerIn: parent
									text: modelData; color: "#e5eaed"
									font.pixelSize: 22; font.bold: true
								}
							}
						}
					}
				}
			}
			Text {
				Layout.fillWidth: true
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 19; color: "#adb7bf"
				objectName: "EngineX_RollQuantize"
				text: {
					const q = root.scTr("/Engine/Master/QuantizeEnabled")
					let status = root.scT("Off · instant")
					if (q && q.state) {
						const part = root.scStemRollGrid(root.scTr("/Client/Preferences/Profile/Application/QuantizeToGrid"))
						status = (part < 1 ? "1/" + Math.round(1 / part) : String(part)) + "  (Cue/Loop)"
					}
					return "Quantize: " + status + "   ·   " + root.scT("Hold to repeat. Release to return to the timeline.")
				}
			}
		},

		ColumnLayout {
			Layout.fillWidth: true
			enabled: root.scUiLoaded
			id: editor
			objectName: "EngineX_PerformancePads"
			spacing: scPage.scSpacing
			// The cursor is local. Editing a pad never writes a snapshot of
			// the other fifteen jobs, including a hidden right-hand bank.
			readonly property int firstCustom: root.scPadModeSlots.indexOf("CUSTOM")
			property int selectedSlot: -1
			readonly property int slot: selectedSlot >= 0 ? selectedSlot : (firstCustom < 0 ? 3 : firstCustom)
			property int pad: 0
			property bool editRight: false
			readonly property int position: pad + (root.scCustomPadsSplit && editRight ? 8 : 0)
			readonly property string mode: root.scPadModeSlots[slot] || "Default"
			readonly property bool custom: mode === "CUSTOM"
			readonly property var modeNames: [] /* @SLOT_NAMES@ */
			readonly property string currentJob: root.scCustomPads[position] || "NONE"
			readonly property var catalog: [] /* @JOB_CATALOG@ */
			property string target: "AUTO_BUILD_UP_8"
			readonly property var selectedGroup: groupFor(target)
			readonly property var families: catalog.filter(function(g) { return g.bank === editor.selectedGroup.bank })
			readonly property bool needsFX: selectedGroup.fx
			function groupFor(job) {
				for (let i = 0; i < catalog.length; ++i) {
					if (catalog[i].jobs.indexOf(job) >= 0) return catalog[i]
				}
				return catalog[0]
			}
			function jobName(job) {
				const item = groupFor(job)
				const label = item.labels[item.jobs.indexOf(job)]
				return root.scT(item.name) + (label ? " " + root.scT(label) : "")
			}
			function assignPad() {
				if (!root.scUiLoaded || slot < 0 || slot > 3 || pad < 0 || pad > 7 || root.scPadJobAll.indexOf(target) < 0) return
				const n = pad + 1 + (root.scCustomPadsSplit && editRight ? 8 : 0)
				const enable = root.scPadModeSlots[slot] === "CUSTOM" ? "" : "&padModeSlot" + (slot + 1) + "=CUSTOM"
				root.scCall("customPad" + n + "=" + encodeURIComponent(target) + enable)
			}
			EntryBase.ListEntry {
				objectName: "EngineX_PerformanceSlot"
				text: "Physical mode button"
				readonly property bool scStopAtEnds: true
				values: ["1", "2", "3", "4"]
				currentValue: values[editor.slot]
				onSelected: function(index) { editor.selectedSlot = index }
			}
			EntryBase.PrefsButtonEntry {
				text: root.scT("Pad Mode Button " + (editor.slot + 1)) + " · " + root.scT(editor.modeNames[Math.max(0, root.scPadModeSlotAll.indexOf(editor.mode))])
				buttonText: editor.custom ? "Use default" : "Set Custom"
				onClicked: {
					editor.selectedSlot = editor.slot
					root.scCall("padModeSlot" + (editor.slot + 1) + "=" + (editor.custom ? "Default" : "CUSTOM"))
				}
			}
			EntryBase.ListEntry {
				text: "Edit pad"
				readonly property bool scStopAtEnds: true
				values: ["1", "2", "3", "4", "5", "6", "7", "8"]
				currentValue: values[editor.pad]
				onSelected: function(index) { editor.pad = index }
			}
			EntryBase.SwitchEntry {
				text: "Separate left and right pads"
				checkedExternally: !!root.scCustomPadsSplit
				onClicked: root.scCall("customPadsSplit=" + (root.scCustomPadsSplit ? 0 : 1))
			}
			EntryBase.ListEntry {
				visible: root.scCustomPadsSplit
				text: "Edit side"
				values: ["Left", "Right"]
				currentValue: values[editor.editRight ? 1 : 0]
				onSelected: function(index) { editor.editRight = index === 1 }
			}
			EntryBase.ListEntry {
				text: "Pad group"
				values: ["Performance pads", "Deck controls", "Stems"]
				currentValue: values[editor.selectedGroup.bank]
				onSelected: function(index) {
					if (editor.selectedGroup.bank !== index) editor.target = editor.catalog.filter(function(g) { return g.bank === index })[0].initial
				}
			}
			EntryBase.ListEntry {
				objectName: "EngineX_PerformanceJob"
				text: "Pad action"
				readonly property var ids: editor.families.map(function(g) { return g.initial })
				values: editor.families.map(function(g) { return g.name })
				currentValue: editor.selectedGroup.name
				onSelected: function(index) {
					const group = editor.families[index]
					if (group && group.name !== editor.selectedGroup.name) editor.target = ids[index]
				}
			}
			EntryBase.ListEntry {
				visible: editor.selectedGroup.jobs.length > 1
				text: root.scT(editor.selectedGroup.unit)
				readonly property var ids: editor.selectedGroup.jobs
				readonly property bool scStopAtEnds: editor.selectedGroup.unit !== "Stem part"
				values: editor.selectedGroup.labels
				currentValue: values[editor.selectedGroup.jobs.indexOf(editor.target)]
				onSelected: function(index) {
					const job = ids[index]
					if (job) editor.target = job
				}
			}
			EntryBase.PrefsButtonEntry {
				objectName: "EngineX_PerformanceAssign"
				readonly property bool same: editor.custom && editor.target === editor.currentJob
				text: (editor.position % 8 + 1) + " · " + editor.jobName(editor.currentJob) + (same ? "" : " → " + editor.jobName(editor.target))
				enabled: !same
				buttonText: same ? "Assigned" : editor.custom ? "Assign pad" : "Set Custom + assign"
				onClicked: if (!same) editor.assignPad()
			}
			Text {
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: "#9ac9de"
				text: editor.custom ? "Press the selected physical mode button without Shift, then use the physical pads." : "Assign changes this mode button to Custom. All Custom buttons share the pad map."
			}
			Text {
				visible: editor.needsFX
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: root.scStemRollEnabled ? "#aeb9c0" : "#ffbe65"
				text: root.scStemPadHint()
			}
		},

		ColumnLayout {
			Layout.fillWidth: true
			enabled: root.scUiLoaded
			objectName: "EngineX_PerformanceKey"
			spacing: scPage.scSpacing
			EntryBase.SwitchEntry {
				text: "Key Shift (Shift + HOT CUE)"
				checkedExternally: !!root.scKeyShiftPads
				onClicked: root.scCall("keyShiftPads=" + (root.scKeyShiftPads ? 0 : 1))
			}
			EntryBase.ListEntry {
				text: "Key Shift Target Cue"
				readonly property var ids: [0, 1, 2, 3, 4, 5, 6, 7, 8]
				enabled: root.scKeyShiftPads && !root.scKeyPlayVocal
				values: ["Off (Key Only)", "Cue 1", "Cue 2", "Cue 3", "Cue 4", "Cue 5", "Cue 6", "Cue 7", "Cue 8"]
				currentValue: values[root.scKeyShiftCue]
				onSelected: function(index) { root.scCall("keyShiftCue=" + ids[index]) }
			}
			EntryBase.SwitchEntry {
				text: "Hold to shift"
				enabled: root.scKeyShiftPads
				checkedExternally: !!root.scKeyPlayHold
				onClicked: root.scCall("keyPlayHold=" + (root.scKeyPlayHold ? 0 : 1))
			}
			EntryBase.ListEntry {
				text: "Key Play scale"
				enabled: root.scKeyShiftPads
				readonly property var ids: ["chromatic", "major", "minor"]
				values: ["Chromatic", "Major", "Minor"]
				currentValue: values[Math.max(0, ids.indexOf(root.scKeyPlayScale))]
				onSelected: function(index) { root.scCall("keyPlayScale=" + ids[index]) }
			}
			EntryBase.ListEntry {
				text: "Pitch glide"
				enabled: root.scKeyShiftPads
				readonly property var ids: ["off", "short", "long"]
				values: ["Off", "Short", "Long"]
				currentValue: values[Math.max(0, ids.indexOf(root.scKeyPlayGlide))]
				onSelected: function(index) { root.scCall("keyPlayGlide=" + ids[index]) }
			}
			EntryBase.SwitchEntry {
				text: "Shift vocal only"
				enabled: root.scKeyShiftPads
				checkedExternally: !!root.scKeyPlayVocal
				onClicked: root.scCall("keyPlayVocal=" + (root.scKeyPlayVocal ? 0 : 1))
			}
			Text {
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: "#9ac9de"
				text: "Shift + HOT CUE enters Key Shift. In Chromatic, use PARAMETER to reach 0…+8. Pads 1–8 shift +1…+8. CUE also performs its usual transport action."
			}
			Text {
				visible: root.scKeyPlayVocal && !root.scStemRollEnabled
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: "#ffbe65"
				text: root.scStemPadHint()
			}
			Text {
				visible: root.scKeyPlayVocal
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: "#ffbe65"
				text: "Vocal only needs a playing vocal stem and bypasses the target Hot Cue."
			}
		},

		ColumnLayout {
			Layout.fillWidth: true
			enabled: root.scUiLoaded
			objectName: "EngineX_PerformanceFX"
			spacing: scPage.scSpacing
			Text {
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: root.scStemRollEnabled ? "#aeb9c0" : "#ffbe65"
				text: root.scRollShiftLayerOn ? root.scT("Hold Shift + pads 5–8 for AutoBuildUp. Release the pad to stop.") : root.scStemPadHint()
			}
			EntryBase.ListEntry {
				text: "AutoBuildUp curve"
				readonly property var ids: ["even", "late", "early"]
				values: ["Even", "Late", "Early"]
				currentValue: values[Math.max(0, ids.indexOf(root.scBuildCurve))]
				onSelected: function(index) { root.scCall("buildCurve=" + ids[index]) }
			}
			EntryBase.SwitchEntry {
				text: "AutoBuildUp space"
				checkedExternally: !!root.scBuildSpace
				onClicked: root.scCall("buildSpace=" + (root.scBuildSpace ? 0 : 1))
			}
			EntryBase.ListEntry {
				text: "Last Word pitch"
				readonly property bool scStopAtEnds: true
				readonly property var ids: [-12, -5, 0, 7, 12]
				values: ["-12", "-5", "0", "7", "12"]
				currentValue: values[Math.max(0, ids.indexOf(root.scWordPitch))]
				onSelected: function(index) { root.scCall("wordPitch=" + ids[index]) }
			}
			EntryBase.SwitchEntry {
				text: "Last Word decay"
				checkedExternally: !!root.scWordDecay
				onClicked: root.scCall("wordDecay=" + (root.scWordDecay ? 0 : 1))
			}
			Text {
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: "#9ac9de"
				text: "Choose actions and beats in Layout → Custom pads. Hold a pad to play; release to return."
			}
		},

		ColumnLayout {
			Layout.fillWidth: true
			enabled: root.scUiLoaded
			id: pairEditor
			objectName: "EngineX_PerformancePair"
			spacing: scPage.scSpacing
			function chooseDeck(left, n) {
				if (n < 1 || n > 4 || n === (left ? root.scGuideA : root.scGuideB)) return
				// Selecting the other side swaps the decks as one valid pair.
				const a = left ? n : (root.scGuideA === n ? root.scGuideB : root.scGuideA)
				const b = !left ? n : (root.scGuideB === n ? root.scGuideA : root.scGuideB)
				root.scCall("guideA=" + a + "&guideB=" + b)
			}
			EntryBase.SwitchEntry {
				objectName: "EngineX_VocalRadar"
				text: "Vocal Radar"
				checkedExternally: !!root.scVocalRadar
				onClicked: root.scCall("vocalRadar=" + (root.scVocalRadar ? 0 : 1))
			}
			Loader { /* @RADAR_ROWS@ */ }
			EntryBase.ListEntry {
				text: "Deck A"
				readonly property bool scStopAtEnds: true
				values: ["1", "2", "3", "4"]
				currentValue: values[root.scGuideA - 1]
				onSelected: function(index) { pairEditor.chooseDeck(true, index + 1) }
			}
			EntryBase.ListEntry {
				text: "Deck B"
				readonly property bool scStopAtEnds: true
				values: ["1", "2", "3", "4"]
				currentValue: values[root.scGuideB - 1]
				onSelected: function(index) { pairEditor.chooseDeck(false, index + 1) }
			}
			EntryBase.ListEntry {
				visible: root.scVocalRadar
				text: "Look ahead (bars)"
				readonly property bool scStopAtEnds: true
				readonly property var ids: [8, 16, 32]
				values: ["8", "16", "32"]
				currentValue: values[Math.max(0, ids.indexOf(root.scRadarBars))]
				onSelected: function(index) { root.scCall("radarBars=" + ids[index]) }
			}
			Text {
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: root.scMinimalVisuals ? "#ffbe65" : "#9ac9de"
				text: root.scMinimalVisuals ? root.scT("Select Standard in Settings → Device → Performance.") : root.scT("One deck previews vocals in teal. Red marks overlap across two decks. Double Drop needs two Hot Cues.")
			}
			EntryBase.SwitchEntry {
				text: "Stem Relay latch"
				checkedExternally: !!root.scRelayLatch
				onClicked: root.scCall("relayLatch=" + (root.scRelayLatch ? 0 : 1))
			}
			EntryBase.SwitchEntry {
				text: "Double Drop guide"
				checkedExternally: !!root.scDropGuide
				onClicked: root.scCall("dropGuide=" + (root.scDropGuide ? 0 : 1))
			}
			EntryBase.ListEntry {
				visible: root.scDropGuide
				text: "A · Hot Cue"
				readonly property bool scStopAtEnds: true
				values: ["1", "2", "3", "4", "5", "6", "7", "8"]
				currentValue: values[root.scGuideCueA - 1]
				onSelected: function(index) { root.scCall("guideCueA=" + (index + 1)) }
			}
			EntryBase.ListEntry {
				visible: root.scDropGuide
				text: "B · Hot Cue"
				readonly property bool scStopAtEnds: true
				values: ["1", "2", "3", "4", "5", "6", "7", "8"]
				currentValue: values[root.scGuideCueB - 1]
				onSelected: function(index) { root.scCall("guideCueB=" + (index + 1)) }
			}
		},

		ColumnLayout {
			Layout.fillWidth: true
			enabled: root.scUiLoaded
			objectName: "EngineX_PerformanceMemory"
			spacing: scPage.scSpacing
			EntryBase.SwitchEntry {
				text: "Mix Memory"
				checkedExternally: !!root.scMixMemory
				onClicked: root.scCall("mixMemory=" + (root.scMixMemory ? 0 : 1))
			}
			EntryBase.SwitchEntry {
				text: "Gig Memory"
				checkedExternally: !!root.scGigMemory
				onClicked: root.scCall("gigMemory=" + (root.scGigMemory ? 0 : 1))
			}
			Text {
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				color: "#9ac9de"
				text: "Mix Memory logs transitions automatically. View history and suggestions in the web console."
			}
		},

		ColumnLayout {
			Layout.fillWidth: true
			enabled: root.scUiLoaded
			objectName: "EngineX_PerformanceStream"
			spacing: scPage.scSpacing
			EntryBase.SwitchEntry {
				text: "Auto Stems for streams"
				checkedExternally: !!root.scStreamStemsAuto
				onClicked: root.scCall("streamStemsAuto=" + (root.scStreamStemsAuto ? 0 : 1))
			}
			Text {
				Layout.fillWidth: true
				Layout.preferredHeight: implicitHeight
				leftPadding: 24; rightPadding: 24
				wrapMode: Text.WordWrap
				font.pixelSize: 20
				readonly property bool available: root.scInstantTarget && root.scInstantStems && !root.scPerfBlocksOptional
				color: available ? "#9ac9de" : "#ffbe65"
				text: {
					if (root.scPerfBlocksOptional) return root.scT("Select Standard in Settings → Device → Performance.")
					if (!root.scInstantTarget) return root.scT("For Instant Stems choose Auto, LAN Computer or Server above. Pair a computer, then turn on Instant Stems.")
					if (!root.scInstantStems) return root.scT("Automatic analysis is paused. Pair a computer and turn on Instant Stems.")
					return root.scT("Requires Instant Stems and a paired computer. Analysis runs in the background after a personal track is cached.")
				}
			}
		}
	]
}
