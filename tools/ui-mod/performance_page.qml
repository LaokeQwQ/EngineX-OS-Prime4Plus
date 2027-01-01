ColumnLayout {
	Layout.fillWidth: true
	visible: root.scBoard === "JC11S"
	spacing: scPage.scSpacing
	// JC11S: keep one cheap row at the top. Opening the editor is not an
	// enable switch and has no side effects on pads or audio.
	EntryBase.PrefsButtonEntry {
		id: scPerformanceTools
		objectName: "EngineX_PerformanceTools"
		property bool expanded: false
		text: "Performance tools"
		// "Open" also names a stock browse mode, so the packer skips that literal.
		buttonText: expanded ? "Collapse" : root.scT("Open")
		onClicked: expanded = !expanded
	}
	Loader {
		Layout.fillWidth: true
		active: scPerformanceTools.expanded
		visible: active && !!item
		sourceComponent: Component {
			ColumnLayout {
				id: scTools
				spacing: scPage.scSpacing
				property int pageIndex: 0
				readonly property bool ready: root.scUiLoaded && root.scBoard === "JC11S"
				readonly property string stemsHint: {
					if (root.scPerformanceMode !== "standard") return root.scT("For Stem FX, select Standard in Settings → Device → Performance Mode.")
					if (root.scOff("stems")) return root.scT("Stems is inactive. Check Stems in the console. After leaving Club, restart Engine when stopped.")
					if (!root.scHasStemsFx) return root.scT("Stems FX Pads unavailable on this system.")
					if (root.scOff("dsp-guards")) return root.scT("Enable DSP Guards in the console to use Stem FX.")
					if (!root.scStemsFxOn) return root.scT("Enable Stems FX Pads here, then play a track with the target stem active.")
					return root.scT("Play a track with prepared Stems. Keep the target part audible.")
				}
				EntryBase.ListEntry {
					objectName: "EngineX_PerformanceSection"
					text: "Performance section"
					readonly property var ids: [0, 1, 2, 3, 4]
					values: ["Pads", "Key Play", "Stem FX", "A / B", "Memory"]
					currentValue: values[scTools.pageIndex]
					onSelected: function(index) { scTools.pageIndex = ids[index] }
				}
				Text {
					Layout.fillWidth: true
					Layout.preferredHeight: implicitHeight
					leftPadding: 24; rightPadding: 24
					wrapMode: Text.WordWrap
					font.pixelSize: 20
					color: "#ffbe65"
					visible: !scTools.ready || root.scPerfSettingsUnsaved
					text: !scTools.ready ? "Loading…" : "Settings are in memory only. Check free space before restarting."
				}
				Loader {
					Layout.fillWidth: true
					active: scTools.ready
					visible: active && !!item
					sourceComponent: [scPadEditor, scKeyEditor, scEffectsEditor, scDeckEditor, scMemoryEditor][scTools.pageIndex]
				}
				Component {
					id: scPadEditor
					ColumnLayout {
						id: editor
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
						EntryBase.SwitchEntry {
							visible: editor.needsFX && root.scHasStemsFx
							text: "Stems FX Pads"
							checkedExternally: !!root.scStemsFx
							onClicked: root.scCall("stemsFx=" + (root.scStemsFx ? 0 : 1))
						}
						Text {
							visible: editor.needsFX
							Layout.fillWidth: true
							Layout.preferredHeight: implicitHeight
							leftPadding: 24; rightPadding: 24
							wrapMode: Text.WordWrap
							font.pixelSize: 20
							color: root.scStemRollEnabled ? "#aeb9c0" : "#ffbe65"
							text: scTools.stemsHint
						}
					}
				}
				Component {
					id: scKeyEditor
					ColumnLayout {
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
						EntryBase.SwitchEntry {
							visible: root.scKeyPlayVocal && root.scHasStemsFx
							text: "Stems FX Pads"
							checkedExternally: !!root.scStemsFx
							onClicked: root.scCall("stemsFx=" + (root.scStemsFx ? 0 : 1))
						}
						Text {
							visible: root.scKeyPlayVocal && !root.scStemRollEnabled
							Layout.fillWidth: true
							Layout.preferredHeight: implicitHeight
							leftPadding: 24; rightPadding: 24
							wrapMode: Text.WordWrap
							font.pixelSize: 20
							color: "#ffbe65"
							text: scTools.stemsHint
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
					}
				}
				Component {
					id: scEffectsEditor
					ColumnLayout {
						objectName: "EngineX_PerformanceFX"
						spacing: scPage.scSpacing
						EntryBase.SwitchEntry {
							text: "Stems FX Pads"
							enabled: root.scHasStemsFx
							checkedExternally: !!root.scStemsFx
							onClicked: root.scCall("stemsFx=" + (root.scStemsFx ? 0 : 1))
						}
						Text {
							Layout.fillWidth: true
							Layout.preferredHeight: implicitHeight
							leftPadding: 24; rightPadding: 24
							wrapMode: Text.WordWrap
							font.pixelSize: 20
							color: root.scStemRollEnabled ? "#aeb9c0" : "#ffbe65"
							text: scTools.stemsHint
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
							text: "Assign an action and beat length in Pads. Hold a physical pad to play. Release to return to the track. Follows Quantize."
						}
					}
				}
				Component {
					id: scDeckEditor
					ColumnLayout {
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
						EntryBase.SwitchEntry {
							text: "Vocal Radar"
							checkedExternally: !!root.scVocalRadar
							onClicked: root.scCall("vocalRadar=" + (root.scVocalRadar ? 0 : 1))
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
							text: root.scMinimalVisuals ? "Deck hints are hidden in Minimal. Select Standard in Settings → Device → Performance Mode." : "Return to the waveforms for deck hints. Drop needs two Hot Cues. Radar needs vocal analysis for both decks."
						}
					}
				}
				Component {
					id: scMemoryEditor
					ColumnLayout {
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
							color: "#9ac9de"
							text: "Auto Stems uses a paired computer and Instant Stems for fully cached personal tracks. View history, suggestions and scenes in the web console."
						}
					}
				}
			}
		}
	}
}
