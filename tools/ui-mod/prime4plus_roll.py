"""PRIME 4+ only: a second, momentary stem Roll bank under physical Shift + ROLL.

The controller and screen live in separate QML engines. The per-deck Planck
switch is the common source of truth; never write the user's pad mappings or
select a native pad mode as a stand-in for this bank.
"""

_CS = "ControlSurfaceModules/ControlSurfaceModules/"
_CONFIG = _CS + "GlobalAssignmentConfig.qml"
_MODE = _CS + "PadModeSelect.qml"
_ACTION = _CS + "ActionPads.qml"
_LED = _CS + "private/ActionPadRGBLed.qml"

_CONTROLLER = r'''    // These Planck handles are created by EmbeddedMain. Resolve them on the
    // first gesture, not during controller startup (the screen may still be loading).
    property var scRollShiftRef: null
    property var scRollReadyRef: null
    property var scRollDeckRefs: []
    readonly property bool scRollShiftLayer: !!(scRollShiftRef && scRollShiftRef.state)
    readonly property bool scRollShiftReady: !!(scRollReadyRef && scRollReadyRef.state)
    readonly property int scRollLayerDecks: scRollShiftLayer && scRollDeckRefs ? scRollDeckRefs.reduce((mask, t, i) => mask | (t && t.state ? 2 << i : 0), 0) : 0
    onScRollShiftLayerChanged: {
        if (!scRollShiftLayer && scRollDeckRefs) {
            for (const t of scRollDeckRefs) if (t && t.state) t.state = false
        }
    }
    onScRollLayerDecksChanged: if (scStemRollCount) scStemRollTick(false, false)
    onScRollShiftReadyChanged: if (!scRollShiftReady && scStemRollCount) scStemRollTick(false, false)
    function scRollButtonIndex() {
        // Before custom slot overrides: read the actual primary modes of this unit.
        const modes = Config.device && Config.device.primaryPadModes
        if (modes) for (let i = 0; i < 4; ++i) if (modes[i] === "ROLL") return i
        return 2 // JC11S: Hot Cue / Loop / Roll / Slicer
    }
    function scIsRollLayer(path) {
        return (scRollLayerDecks & scBeatJumpBit(path)) !== 0
    }
    function scLeaveRollLayer(path) {
        const t = scRollDeckRefs[scDeckSlotFromPath(path)]
        if (t) t.state = false
    }
    function scRollModePress(path, button) {
        if (!scGlobalConfig.shift || button !== scRollButtonIndex()) {
            if (scIsRollLayer(path)) scLeaveRollLayer(path)
            return false // leave ordinary mode selection, including custom and secondary modes, to EngineX
        }
        if (!scRollShiftRef) scRollShiftRef = scPadTranslator("/GUI/Scripted/EngineXRollShiftLayer")
        if (!scRollShiftLayer) return false
        if (!scRollReadyRef) scRollReadyRef = scPadTranslator("/GUI/Scripted/EngineXRollShiftReady")
        const slot = scDeckSlotFromPath(path)
        if (!scRollDeckRefs[slot]) scRollDeckRefs = [1, 2, 3, 4].map(n => scPadTranslator("/GUI/Scripted/EngineXRollLayerDeck" + n))
        const t = scRollDeckRefs[slot]
        if (!t) return true // never turn a gesture owned by this bank into a shifted native command
        if (t.state) {
            scLeaveRollLayer(path)
            return true
        }
        if (scIsKeyShift(path)) scSetKeyShift(path, false)
        if (scBeatJumpDecks & scBeatJumpBit(path)) scSetBeatJump(path, false)
        if (scIsCustomBeatJump(path)) scSetCustomBeatJump(path, false)
        if (scIsCustomPads(path)) scSetCustomPads(path, false)
        t.state = true
        return true
    }
    function scRollLayerJob(path, number) {
        const vocal = number <= 4, div = 8 >> ((number - 1) & 3)
        return {mode: "STEM_ROLL", rollLayer: true, part: vocal ? 0 : 2, div: div,
                enabled: "/GUI/Scripted/EngineXRollShiftReady",
                state: path + "Stems/" + (vocal ? "VocalState" : "DrumsState"),
                light: vocal ? "#db63f5" : "#20c9c4",
                text: (vocal ? "VOCAL " : "DRUMS ") + (div === 1 ? "1" : "1/" + div)}
    }
'''

_MODE_STATE = r'''    readonly property bool scRollLayerOn: typeof globalConfig !== "undefined" && !!globalConfig && !!globalConfig.scRollLayerDecks && globalConfig.scIsRollLayer(deckConfig.activeDeckPath)
    // The surface can change deck before the old mode notification reaches us.
    // Keep the owner from the physical gesture, not a binding to the new deck.
    property string scRollOwnerPath: ""
    function scEndRollLayer() {
        if (scRollOwnerPath && typeof globalConfig !== "undefined" && globalConfig)
            globalConfig.scLeaveRollLayer(scRollOwnerPath)
        scRollOwnerPath = ""
    }
    Connections {
        target: module.scRollLayerOn ? globalConfig.scPadTranslator(deckConfig.activeDeckPath + "Track/SongLoading") : null
        ignoreUnknownSignals: true
        function onStateChanged() { if (target && target.state) module.scEndRollLayer() }
    }
    Connections {
        target: module.scRollLayerOn ? globalConfig.scPadTranslator(deckConfig.activeDeckPath + "Track/SongLoaded") : null
        ignoreUnknownSignals: true
        function onStateChanged() { module.scEndRollLayer() }
    }
    Connections {
        target: module.scRollLayerOn ? globalConfig.scPadTranslator(deckConfig.activeDeckPath + "Track/TrackNetworkPath") : null
        ignoreUnknownSignals: true
        function onStringChanged() { module.scEndRollLayer() }
        function onStateChanged() { module.scEndRollLayer() }
    }
    Connections {
        target: module.scRollLayerOn ? globalConfig.scPadTranslator(deckConfig.activeDeckPath + "Track/TrackUri") : null
        ignoreUnknownSignals: true
        function onStringChanged() { module.scEndRollLayer() }
        function onStateChanged() { module.scEndRollLayer() }
    }
'''

_MODE_PRESS = r'''                        const wasRollLayer = !!globalConfig.scRollLayerDecks && globalConfig.scIsRollLayer(deckConfig.activeDeckPath)
                        if (typeof globalConfig.scRollModePress === "function" && globalConfig.scRollModePress(deckConfig.activeDeckPath, model.index)) {
                            // Planck may echo the write after this gesture. Never lose the owner on a deck switch.
                            module.scRollOwnerPath = deckConfig.activeDeckPath
                            return
                        }
'''

_TILE = r'''    readonly property bool scRollLayerOn: {
        if (typeof root === "undefined" || !root || !root.scRollShiftLayer || !root.scRollLayerDeckRefs || !root.scRollLayerDeckRefs[deckIndex - 1]) return false
        const p = Planck.getProperty("/GUI/Scripted/EngineXRollLayerDeck" + deckIndex)
        return !!(p && p.translator && p.translator.state)
    }
    function scRollLayerTile(index) {
        const vocal = index < 4, div = 8 >> (index & 3)
        const path = "/Engine/Deck" + deckIndex + "/", part = path + "Stems/" + (vocal ? "Vocal" : "Drums")
        const on = function(key) { const p = Planck.getProperty(key); return !!(p && p.translator && p.translator.state) }
        const note = !on("/GUI/Scripted/EngineXRollShiftReady") ? root.scT("Check stems / DSP")
                   : !on(part + "State") ? root.scT("Need stems")
                   : !on(path + "PlayState") ? root.scT("Play track")
                   : !on(part + "BackgroundActive") ? root.scT(vocal ? "Unmute vocal" : "Unmute drums") : ""
        return {text: root.scT(vocal ? "Vocal" : "Drums") + " " + (div === 1 ? "1" : "1/" + div),
                note: note, light: vocal ? "#db63f5" : "#20c9c4", fx: true,
                out: !note && root.scStemRollLit(deckIndex, vocal, div)}
    }
'''


def _extend(out, path, needle, replacement):
    """Change one EngineX insertion, failing the pack if the upstream anchor moved."""
    changes = out[path]
    if sum(new.count(needle) for _, new in changes) != 1:
        raise ValueError(f"{path}: expected one Roll anchor: {needle!r}")
    for i, (old, new) in enumerate(changes):
        if needle in new:
            changes[i] = old, new.replace(needle, replacement, 1)
            return


def apply(out, root):
    def before(path, needle, prefix):
        _extend(out, path, needle, prefix + needle)

    before(_CONFIG, "    property var scStemRollSlots: []", _CONTROLLER)
    before(_CONFIG, "        if (!scIsCustomPads(deck.activeDeckPath)) return null",
           "        if (scGlobalConfig.scRollLayerDecks && scIsRollLayer(deck.activeDeckPath)) return scRollLayerJob(deck.activeDeckPath, padIndex)\n")
    before(_CONFIG, "            if (scCustomPadDecks & mask & (1 << d))",
           '            if (scRollLayerDecks & mask & (1 << d)) scLeaveRollLayer("/Engine/Deck" + d + "/")\n')

    # Keep the duration, quantize, owner ID and HTTP lease implementation shared.
    # Only these four fixed lengths per row may run independently of Stems Echo.
    _extend(out, _CONFIG, "if (!scStemsFx || out.scRoll) return false",
            "if (out.scRoll || (job.rollLayer ? !scIsRollLayer(path) : !scStemsFx)) return false")
    # Relay uses the same property. Only the down handler for a Roll tests the
    # part immediately after resolving the gate; leave the Relay reads intact.
    _extend(out, _CONFIG, 'const gate = scPadTranslator("/GUI/Scripted/EngineXStemRollEnabled")'
            '\n        if (d < 0 || !gate || !gate.state || !part',
            'const gate = job.rollLayer ? scRollReadyRef : scPadTranslator("/GUI/Scripted/EngineXStemRollEnabled")'
            '\n        if (d < 0 || !gate || !gate.state || !part')
    _extend(out, _CONFIG, "gate: gate, keyPlay: !!job.keyPlay,",
            "gate: gate, rollLayer: !!job.rollLayer, keyPlay: !!job.keyPlay,")
    _extend(out, _CONFIG, "(customOnly && h.keyPlay)", "(customOnly && (h.keyPlay || h.rollLayer))")
    _extend(out, _CONFIG, "!scStemsFx || !(h.keyPlay ? scIsKeyShift(h.path) : scIsCustomPads(h.path))",
            "!(h.rollLayer ? scIsRollLayer(h.path) : scStemsFx && (h.keyPlay ? scIsKeyShift(h.path) : scIsCustomPads(h.path)))")
    _extend(out, _CONFIG, "if (scStemRollCount) scStemRollTick(true, false);",
            "if (scStemRollCount) scStemRollTick(false, false);")

    before(_MODE, "    property string scLastDeckPath:", _MODE_STATE)
    before(_MODE, "        function onActiveDeckPathChanged() {",
           "        Component.onDestruction: module.scEndRollLayer()\n")
    for signal in ("onActiveDeckPathChanged", "onPadsModeChanged"):
        anchor = f"        function {signal}() {{\n"
        _extend(out, _MODE, anchor, anchor + '            if (module.scRollOwnerPath) module.scEndRollLayer()\n')
    before(_MODE, "                        if (globalConfig.shift) {", _MODE_PRESS)
    # The layer leaves the native mode selected underneath. As with Custom,
    # reselect an already-lit native button instead of toggling its second mode.
    _extend(out, _MODE, "if (cppLit && ((wasBank || wasCustomOwned || wasCustomBeatJump)",
            "if (cppLit && ((wasRollLayer || wasBank || wasCustomOwned || wasCustomBeatJump)")
    _extend(out, _MODE, "bool lit: module.scBeatJumpOn",
            "bool lit: module.scRollLayerOn ? model.index === globalConfig.scRollButtonIndex()\n                : module.scBeatJumpOn")
    _extend(out, _MODE, "bool flash: (module.scBeatJumpOn", "bool flash: (module.scRollLayerOn || module.scBeatJumpOn")
    _extend(out, _MODE, "color color: module.scBeatJumpOn",
            "color color: module.scRollLayerOn ? (model.index === globalConfig.scRollButtonIndex() ? globalConfig.padsModeSelectedAltColor : module.scDimModeColor)\n                : module.scBeatJumpOn")

    # Even a rejected press belongs to this bank until the physical up, including
    # after a deck switch. A stock press held across entry still gets its own up.
    before(_ACTION, "                    property bool scJobHeld: false",
           "                    property bool scRollLayerHeld: false\n")
    before(_ACTION, "                        if (value > 0 && assignmentEnabled && globalConfig.scParameterPadPress)",
           '''                        if (typeof scRollLayerHeld !== "undefined" && scRollLayerHeld) {
                            if (value > 0) return
                            scRollLayerHeld = false
                            if (!scJobHeld) return
                        }
''')
    before(_ACTION, "                        if (scJob && (value > 0 || !scStockHeld))",
           '''                        if (scJob && scJob.rollLayer && value > 0) {
                            if (scStockHeld || scJobHeld) return
                            if (assignmentEnabled) scRollLayerHeld = true
                        }
''')
    _extend(out, _LED, "listenToEditable: !scBeatJumpOn", "listenToEditable: !(scJob && scJob.rollLayer) && !scBeatJumpOn")
    _extend(out, _LED, "listenToFlash: deckConfig.inDJMode && !scBeatJumpOn",
            "listenToFlash: deckConfig.inDJMode && !(scJob && scJob.rollLayer) && !scBeatJumpOn")
    _extend(out, _LED, "offColor: {\n        if (scPadsEnabled)",
            "offColor: {\n        if (scJob && scJob.rollLayer) {\n            scPadsEnabled ? Qt.darker(scJob.light, 3.5) : globalConfig.padDisabledColor\n        } else if (scPadsEnabled)")

    screen = root + "Items/Pads/Pads.qml"
    before(screen, "    readonly property var pScBeatJumpMode:", _TILE)
    before(screen, "        const job = root.scCustomPadsNow[",
           '        if (typeof scRollLayerOn !== "undefined" && scRollLayerOn) return scRollLayerTile(index)\n')
    _extend(out, screen, "active: pads.scCustomPads", "active: pads.scRollLayerOn || pads.scCustomPads")
    _extend(out, screen, "visible: pads.scBeatJumpTiles === 0 && !pads.scCustomPads",
            "visible: pads.scBeatJumpTiles === 0 && !pads.scCustomPads && !pads.scRollLayerOn")
    _extend(out, screen, "model: pads.padViewDeckModeSelect.padViews.length\n                        delegate: Rectangle",
            "model: pads.scRollLayerOn ? 8 : pads.padViewDeckModeSelect.padViews.length\n                        delegate: Rectangle")
    _extend(out, screen, "text: customTile.tName &&",
            'text: customTile.job.note ? customTile.job.text + "\\n" + customTile.job.note : customTile.tName &&')
    _extend(out, screen, "opacity: customTile.there ? 1 : 0.5\n                                font: Style.mainFont(16)",
            """opacity: customTile.there ? 1 : 0.5
                                font: Style.mainFont(customTile.job.note ? 11 : 16)
                                fontSizeMode: pads.scRollLayerOn ? Text.Fit : Text.FixedSize
                                minimumPixelSize: 9""")
    before(root + "Items/Pads/PadModeSelectDialogue.qml",
           '                                    const scShown = Planck.getProperty("/GUI/Scripted/EngineXBeatJumpDeck"',
           '''                                    const scRoll = Planck.getProperty("/GUI/Scripted/EngineXRollLayerDeck" + padModeSelect.deckIndex)
                                    if (scRoll && scRoll.translator && scRoll.translator.state) scRoll.translator.state = false
''')
