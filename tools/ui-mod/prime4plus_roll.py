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

# Shared verbatim by the controller and screen. The per-part Action may
# register later than the track on Engine DJ renders. Track/Stemmed witnesses
# availability only, never whether the part is audible (including EQ mutes).
_ROLL_INPUT = r'''    function scRollInput(path, vocal) {
        const get = function(key) {
            const p = Planck.getProperty(path + key)
            return p && p.translator
        }
        const key = "Stems/" + (vocal ? "Vocal" : "Drums")
        const part = get(key + "State"), file = get("Track/Stemmed")
        const uri = get("Track/TrackUri"), net = get("Track/TrackNetworkPath")
        const fromFile = !!(file && file.state === true)
        const fallback = fromFile && !(part && part.state === true)
        return {path: path, loaded: get("Track/SongLoaded"), loading: get("Track/SongLoading"),
                uri: uri, net: net, address: uri && uri.string, song: net && net.string,
                file: file, fromFile: fromFile, active: get(key + "BackgroundActive"),
                ready: fallback ? file : part, state: path + (fallback ? "Track/Stemmed" : key + "State")}
    }
    function scRollInputReady(s) {
        return !!(s && s.loaded && s.loaded.state === true && s.loading && s.loading.state === false &&
                  s.ready && s.ready.state === true && !!(s.file && s.file.state === true) === s.fromFile &&
                  (!s.fromFile || (typeof s.address === "string" && s.address) ||
                   (typeof s.song === "string" && s.song)) && (s.uri && s.uri.string) === s.address &&
                  (s.net && s.net.string) === s.song)
    }
'''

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
        // On an early gesture the normal settings poll may not have bound the curve/space word yet.
        if (!scGlobalConfig.scPerformanceReady && typeof scGlobalConfig.scBindPerformance === "function")
            scGlobalConfig.scBindPerformance()
        if (scIsKeyShift(path)) scSetKeyShift(path, false)
        if (scBeatJumpDecks & scBeatJumpBit(path)) scSetBeatJump(path, false)
        if (scIsCustomBeatJump(path)) scSetCustomBeatJump(path, false)
        if (scIsCustomPads(path)) scSetCustomPads(path, false)
        t.state = true
        return true
    }
    function scRollLayerStop(path, part) {
        const slot = scDeckSlotFromPath(path)
        if (slot < 0) return
        for (let i = 0; i < 2; ++i) {
            const h = scStemRollSlots[2 * slot + i]
            if (h && h.rollLayer && h.path === path && (part < 0 || h.part === part)) scStemRollUp(h)
        }
    }
    function scRollLayerJob(path, number) {
        const vocal = number <= 4, column = (number - 1) & 3, div = 8 >> column
        let job = null
        if (!vocal) {
            // Shift previews Build on the lower row. The pad already in use keeps its
            // own lamp until release, even when Shift comes up (or down) first.
            const held = scStemRollSlots[2 * scDeckSlotFromPath(path) + 1]
            const lamp = held && held.rollLayer ? held.lamp : 0
            if (lamp === 33 + column || (scGlobalConfig.shift && lamp !== div)) {
                job = scPadJobOf("AUTO_BUILD_UP_" + (4 << column), path, true)
                job.buildLayer = true
            }
        }
        if (!job) job = {mode: "STEM_ROLL", part: vocal ? 0 : 2, div: div,
                         light: vocal ? "#db63f5" : "#20c9c4",
                         text: (vocal ? "VOCAL " : "DRUMS ") + (div === 1 ? "1" : "1/" + div)}
        const input = scRollInput(path, vocal)
        job.rollLayer = true
        job.rollInput = input
        job.enabled = "/GUI/Scripted/EngineXRollShiftReady"
        job.state = input.state
        job.rollAvailable = scRollInputReady(input) && !!(input.active && input.active.state === true)
        return job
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

# Release by gesture owner on a mute or source transition, not at the next
# lease renewal. No extra polling, and the other part/deck keeps playing.
for _field, _part in (("Track/Stemmed", -1), ("PlayState", -1),
                      ("Stems/VocalState", 0), ("Stems/VocalBackgroundActive", 0),
                      ("Stems/DrumsState", 2), ("Stems/DrumsBackgroundActive", 2)):
    _when = "target" if _field == "Track/Stemmed" else "target && !target.state"
    _MODE_STATE += f'''    Connections {{
        target: module.scRollLayerOn ? globalConfig.scPadTranslator(deckConfig.activeDeckPath + "{_field}") : null
        ignoreUnknownSignals: true
        function onStateChanged() {{
            if ({_when} && globalConfig.scStemRollCount && module.scRollOwnerPath === deckConfig.activeDeckPath)
                globalConfig.scRollLayerStop(module.scRollOwnerPath, {_part})
        }}
    }}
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
        const vocal = index < 4, column = index & 3, div = 8 >> column
        const buildHeld = !vocal && root.scStemRollLit(deckIndex, false, 33 + column)
        const rollHeld = !buildHeld && root.scStemRollLit(deckIndex, vocal, div)
        const build = buildHeld || (!vocal && root.scShiftHeld && !rollHeld)
        const path = "/Engine/Deck" + deckIndex + "/", input = scRollInput(path, vocal)
        const on = function(key) { const p = Planck.getProperty(key); return !!(p && p.translator && p.translator.state) }
        const note = !on("/GUI/Scripted/EngineXRollShiftReady") ? root.scT("Check stems / DSP")
                   : !scRollInputReady(input) ? root.scT("Need stems")
                   : !input.active || input.active.state !== true ? root.scT(vocal ? "Unmute vocal" : "Unmute drums") : ""
        const text = build ? root.scT("AutoBuildUp") + " " + (4 << column)
                           : root.scT(vocal ? "Vocal" : "Drums") + " " + (div === 1 ? "1" : "1/" + div)
        return {text: text, note: note, light: build ? "#ff9b42" : vocal ? "#db63f5" : "#20c9c4", fx: true,
                out: !note && (rollHeld || buildHeld) && on(path + "PlayState")}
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


_GRID = r'''    function scStemRollGrid(q) {
        // The Profile can publish its current label before the list model
        // has refreshed. Use real labels, never hard-code a vendor enum.
        if (!q) return 1
        const labels = [q.string, q.entries && q.entries[q.index]]
        for (let i = 0; i < labels.length; ++i) {
            const text = String(labels[i] || "").replace(/[⁄∕／]/g, "/").replace(/\s/g, "")
                         .replace("⅛", "1/8").replace("¼", "1/4").replace("½", "1/2")
            const m = /^(1\/(?:2|4|8|16|32)|1|2|4|0[.,](?:5|25|125|0625|03125))(?:beats?|拍|tiempos?)?$/i.exec(text)
            if (m) return m[1].indexOf("/") < 0 ? Number(m[1].replace(",", ".")) : 1 / Number(m[1].slice(2))
        }
        return 1
    }'''

_START = r'''    function scStemRollStart(path) {
        const q = scPadTranslator("/Engine/Master/QuantizeEnabled")
        if (!q || !q.state) return -1
        const beat = scPadTranslator(path + "BeatNumber")
        const pos = scPadTranslator(path + "Track/TrackPosition")
        const sr = scPadTranslator(path + "Track/SampleRate")
        const bpm = scPadTranslator(path + "OriginalBPM")
        if (!beat || !pos || !sr || !bpm) return -1
        const at = pos.unnormalized, rate = sr.value, b = beat.unnormalized, tempo = bpm.unnormalized
        if (!(at >= 0 && at < 4294967295 && rate >= 8000 && rate <= 192000 &&
              b >= 0 && isFinite(b) && tempo >= 20 && tempo <= 400)) return -1
        const step = scStemRollGrid(scPadTranslator("/Client/Preferences/Profile/Application/QuantizeToGrid"))
        // Source frames already follow pitch and Sync. Wall time, UI
        // arrival time and CurrentBPM would each move the grid twice.
        const frames = rate * 60 / tempo, phase = b % step
        const past = phase * frames
        // Prefer the closer boundary when it is safely in the history.
        // Reserve 15k frames for stretch look-ahead and transport jitter.
        // A tie goes forward, and we never quantize before the track.
        const late = phase < step * 0.5 && past <= Math.min(rate * 0.25, 16000) && past <= at
        const frame = Math.round(at + (late ? -past : frames * (step - phase)))
        return frame >= 0 && frame < 4294967295 ? frame : -1
    }'''


def _replace_clock(out, name, body):
    prefix = "    function " + name + "("
    candidates = [after for _, after in out[_CONFIG] if prefix in after]
    if len(candidates) != 1:
        raise ValueError(f"expected one {name} controller function")
    text = candidates[0]
    start = text.index(prefix)
    end = text.index("\n    }", start) + len("\n    }")
    _extend(out, _CONFIG, text[start:end], body)


def apply(out, root):
    # The existing JC11S post-pass runs once after all common edits exist.
    # The boot guard is a distinct transform; it never depends on Roll mode.
    import prime4plus_boot
    prime4plus_boot.apply(out, root)
    _replace_clock(out, "scStemRollGrid", _GRID)
    _replace_clock(out, "scStemRollStart", _START)

    def before(path, needle, prefix):
        _extend(out, path, needle, prefix + needle)

    # Reuse the identical parser for the read-only live quantize legend.
    before(root + "EmbeddedMain.qml", "function scPublishRollShift() {",
           _GRID.strip() + "\n\t")
    before(_CONFIG, "    property var scStemRollSlots: []", _ROLL_INPUT + _CONTROLLER)
    before(_CONFIG, "        if (!scIsCustomPads(deck.activeDeckPath)) return null",
           "        if (scGlobalConfig.scRollLayerDecks && scIsRollLayer(deck.activeDeckPath)) return scRollLayerJob(deck.activeDeckPath, padIndex)\n")
    before(_CONFIG, "            if (scCustomPadDecks & mask & (1 << d))",
           '            if (scRollLayerDecks & mask & (1 << d)) scLeaveRollLayer("/Engine/Deck" + d + "/")\n')

    # Keep the duration, quantize, owner ID and HTTP lease implementation shared.
    # Share the custom pad encoder (curve, space, length, lamp). Only this bank's
    # explicit Build gesture and the fixed lengths are independent of Stems Echo.
    _extend(out, _CONFIG, "function scPadJobOf(token, deckPath) {",
            "function scPadJobOf(token, deckPath, layerBuild) {")
    build = '        } else if (kind === "AUTO_BUILD_UP" || kind === "LAST_WORD") {\n            if ('
    _extend(out, _CONFIG, build + "!scStemsFx ||",
            build + '(!scStemsFx && !(layerBuild && kind === "AUTO_BUILD_UP")) ||')
    _extend(out, _CONFIG, "if (!(job.keyPlay && job.resume) && (scGlobalConfig.shift || scGlobalConfig.leftParameter))",
            "if (!(job.keyPlay && job.resume) && (scGlobalConfig.leftParameter || "
            "!!scGlobalConfig.shift !== !!(job.rollLayer && job.buildLayer)))")
    _extend(out, _CONFIG, "if (!scStemsFx || out.scRoll) return false",
            "if (out.scRoll || (job.rollLayer ? !scIsRollLayer(path) || !job.rollAvailable || "
            "!scRollInputReady(job.rollInput) || job.rollInput.path !== path : !scStemsFx)) return false")
    # Relay uses the same property. Only the down handler for a Roll tests the
    # part immediately after resolving the gate; leave the Relay reads intact.
    _extend(out, _CONFIG, 'const gate = scPadTranslator("/GUI/Scripted/EngineXStemRollEnabled")'
            '\n        if (d < 0 || !gate || !gate.state || !part',
            'const gate = job.rollLayer ? scRollReadyRef : scPadTranslator("/GUI/Scripted/EngineXStemRollEnabled")'
            '\n        if (d < 0 || !gate || !gate.state || !part')
    _extend(out, _CONFIG, "gate: gate, keyPlay: !!job.keyPlay,",
            "gate: gate, rollLayer: !!job.rollLayer, rollInput: job.rollInput, keyPlay: !!job.keyPlay,")
    _extend(out, _CONFIG, "(customOnly && h.keyPlay)", "(customOnly && (h.keyPlay || h.rollLayer))")
    _extend(out, _CONFIG, "!scStemsFx || !(h.keyPlay ? scIsKeyShift(h.path) : scIsCustomPads(h.path))",
            "!(h.rollLayer ? scIsRollLayer(h.path) && scRollInputReady(h.rollInput) : scStemsFx && (h.keyPlay ? scIsKeyShift(h.path) : scIsCustomPads(h.path)))")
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
    _extend(out, _LED, 'deckConfig.performanceModesEnabled && scJob.mode !== "NONE"',
            'deckConfig.performanceModesEnabled && scJob.mode !== "NONE" && (!scJob.rollLayer || scJob.rollAvailable)')
    _extend(out, _LED, "listenToEditable: !scBeatJumpOn", "listenToEditable: !(scJob && scJob.rollLayer) && !scBeatJumpOn")
    _extend(out, _LED, "listenToFlash: deckConfig.inDJMode && !scBeatJumpOn",
            "listenToFlash: deckConfig.inDJMode && !(scJob && scJob.rollLayer) && !scBeatJumpOn")
    _extend(out, _LED, "offColor: {\n        if (scPadsEnabled)",
            "offColor: {\n        if (scJob && scJob.rollLayer) {\n            scPadsEnabled ? Qt.darker(scJob.light, 3.5) : globalConfig.padDisabledColor\n        } else if (scPadsEnabled)")

    screen = root + "Items/Pads/Pads.qml"
    before(screen, "    readonly property var pScBeatJumpMode:", _ROLL_INPUT + _TILE)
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
