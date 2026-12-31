    // One owner per deck for both hardware and screen pads. Nothing polls when idle.
    readonly property bool scKeyPlayActive: scKeyPlayVocal || scKeyPlayHold || scKeyPlayGlide !== "off" || scKeyPlayScale !== "chromatic"
    property var scKeyPlayVoices: [null, null, null, null]
    property int scKeyPlayInterval: 0
    onScKeyPlayHoldChanged: if (scKeyPlayInterval) scKeyPlayStopAll()
    onScKeyPlayVocalChanged: if (scKeyPlayInterval) scKeyPlayStopAll()
    onScKeyPlayScaleChanged: if (scKeyPlayInterval) scKeyPlayStopAll()
    onScKeyPlayGlideChanged: if (scKeyPlayInterval) scKeyPlayStopAll()

    Timer {
        interval: scGlobalConfig.scKeyPlayInterval || 120
        running: scGlobalConfig.scKeyPlayInterval > 0
        repeat: true
        onTriggered: scGlobalConfig.scKeyPlayTick()
    }

    function scKeyPlaySchedule() {
        let interval = 0
        for (let i = 0; i < 4; ++i) {
            const v = scKeyPlayVoices[i]
            if (!v) continue
            if (v.glide) { interval = 16; break }
            interval = 120
        }
        if (scKeyPlayInterval !== interval) scKeyPlayInterval = interval
    }

    function scKeyPlayOwned(v) {
        if (!v.loaded.state || (v.loading && v.loading.state) || (v.uri && v.uri.string !== v.track)) return false
        if (v.vocal) {
            const h = scStemRollSlots[2 * v.slot]
            return !!(v.roll && h && h.id === v.roll.id && h.playing.state && h.ready.state && h.active.state && h.gate.state)
        }
        // The DJ may have adjusted Key or disabled Key Lock during a hold/glide.
        const actual = Math.round(v.offset.unnormalized)
        if (!v.lock.state && !(v.waitLock && Date.now() < v.waitLock)) return false
        if (v.lock.state) v.waitLock = 0
        if (actual === v.expected) {
            v.waitKey = 0
            return true
        }
        // Planck can echo a write after a fast release. Accept only the exact
        // last observed value for a bounded round trip; never chase a manual edit.
        return !!v.waitKey && Date.now() < v.waitKey && actual === v.previous
    }

    function scKeyPlayWrite(v, target) {
        const delta = target - v.expected
        if (!delta) return true
        const canReset = v.reset && v.reset.editable !== false
        if (!target && canReset) {
            v.reset.state = true
        } else {
            const viaZero = !v.glide && canReset && 1 + Math.abs(target) < Math.abs(delta)
            const steps = viaZero ? target : delta
            const step = steps > 0 ? v.inc : v.dec
            if (!step || step.editable === false || Math.abs(steps) > 24) return false
            if (viaZero) v.reset.state = true
            for (let i = 0; i < Math.abs(steps); ++i) step.state = true
        }
        if (!v.waitKey) v.previous = v.expected
        v.expected = target
        v.waitKey = Math.round(v.offset.unnormalized) === target ? 0 : Date.now() + 90
        return true
    }

    function scKeyPlayCurrent(path) {
        const h = scStemRollSlots[2 * scDeckSlotFromPath(path)]
        return h && h.keyPlay ? (h.div & 255) - 12 : 0
    }

    function scKeyPlayTarget(v, semi, resume) {
        const glide = scKeyPlayGlide === "long" ? 2 : scKeyPlayGlide === "short" ? 1 : 0
        v.target = semi
        if (v.vocal) {
            // A rejected stem lease must not move the deck, enable Key Lock or launch a cue.
            const job = {keyPlay: true, resume: !!resume, part: 0, state: v.path + "Stems/VocalState", div: 0x3000 + 256 * glide + (semi + 12)}
            const out = {}
            if (!scStemRollDown(job, v.path, out)) return false
            v.roll = out.scRoll
            if (v.display) v.display.value = (semi + 13) / 32
            return true
        }
        v.glide = glide && semi !== v.expected ? (glide === 2 ? 360 : 120) : 0
        if (!v.glide) return scKeyPlayWrite(v, semi)
        v.from = v.expected
        v.start = Date.now()
        return true
    }

    function scKeyPlayReleaseCue(v, key) {
        if (!key.cue) return
        for (let i = 0; i < v.keys.length; ++i) {
            if (v.keys[i].cue === key.cue) return
        }
        key.cue.value = 0
    }

    function scKeyPlayStop(path, resetting) {
        const slot = scDeckSlotFromPath(path), v = scKeyPlayVoices[slot]
        if (!v) return
        scKeyPlayVoices[slot] = null
        while (v.keys.length) scKeyPlayReleaseCue(v, v.keys.pop())
        if (v.vocal) {
            scStemRollUp(v.roll)
            if (v.display) v.display.value = 0
        } else if (v.hold && scKeyPlayOwned(v)) {
            if (!resetting) scKeyPlayWrite(v, v.base)
            if (v.unlock && v.lock.editable !== false) v.lock.state = false
        }
        scKeyPlaySchedule()
    }

    function scKeyPlayStopAll() {
        for (let i = 0; i < 4; ++i) {
            const v = scKeyPlayVoices[i]
            if (v) scKeyPlayStop(v.path)
        }
    }

    function scKeyPlaySettle(v) {
        // Latch is native for whole tracks; only a nonzero Vocal latch needs a lease.
        if (!v.keys.length && !v.glide && (v.hold || !v.vocal || !v.target)) scKeyPlayStop(v.path)
        else scKeyPlaySchedule()
    }

    function scKeyPlayTick() {
        for (let i = 0; i < 4; ++i) {
            const v = scKeyPlayVoices[i]
            if (!v) continue
            if (!scIsKeyShift(v.path) || !scKeyPlayOwned(v)) {
                scKeyPlayStop(v.path)
                continue
            }
            if (!v.glide || v.waitKey || v.waitLock) continue
            const elapsed = Date.now() - v.start
            const progress = elapsed < 0 ? 1 : Math.min(1, elapsed / v.glide)
            const next = Math.round(v.from + (v.target - v.from) * progress)
            if (!scKeyPlayWrite(v, next)) scKeyPlayStop(v.path)
            else if (progress === 1) {
                v.glide = 0
                scKeyPlaySettle(v)
            }
        }
    }

    function scKeyPlayReset(path) {
        scKeyPlayStop(path, true)
        if (!scKeyPlayVocal) {
            const reset = scPadTranslator(path + "Track/KeyReset")
            if (reset && reset.editable !== false) reset.state = true
        }
        return true
    }

    function scKeyPlayDown(path, semi, touch) {
        const slot = scDeckSlotFromPath(path), base = path + "Track/"
        if (slot < 0 || !scIsKeyShift(path) || !(semi >= -12 && semi <= 12) || Math.round(semi) !== semi) return true
        if (scKeyPlayVocal && (scGlobalConfig.shift || scGlobalConfig.leftParameter)) return true
        let v = scKeyPlayVoices[slot]
        if (v && (v.vocal !== scKeyPlayVocal || v.hold !== scKeyPlayHold || !scKeyPlayOwned(v))) {
            scKeyPlayStop(path)
            v = null
        }
        if (!v) {
            const loaded = scPadTranslator(base + "SongLoaded"), loading = scPadTranslator(base + "SongLoading")
            if (!loaded || !loaded.state || (loading && loading.state)) return true
            let uri = scPadTranslator(base + "TrackUri")
            if (!uri || !uri.string) uri = scPadTranslator(base + "TrackNetworkPath")
            v = {slot: slot, path: path, vocal: scKeyPlayVocal, hold: scKeyPlayHold, keys: [],
                 loaded: loaded, loading: loading, uri: uri, track: uri && uri.string}
            if (v.vocal) {
                v.display = scPadTranslator("/GUI/Scripted/EngineXKeyPlayVoice" + (slot + 1))
            } else {
                v.offset = scPadTranslator(base + "KeyOffset")
                v.lock = scPadTranslator(base + "KeyLock")
                if (!v.offset || !v.lock || (!v.lock.state && v.lock.editable === false)) return true
                v.base = v.expected = Math.round(v.offset.unnormalized)
                if (!(v.base >= -12 && v.base <= 12)) return true
                v.inc = scPadTranslator(base + "IncrementKey")
                v.dec = scPadTranslator(base + "DecrementKey")
                v.reset = scPadTranslator(base + "KeyReset")
                v.unlock = !v.lock.state
                if (v.unlock) {
                    v.lock.state = true
                    if (!v.lock.state) v.waitLock = Date.now() + 90
                }
            }
            scKeyPlayVoices[slot] = v
        }
        if (!scKeyPlayTarget(v, semi)) {
            scKeyPlayStop(path)
            return true
        }
        const key = {scKeyPlay: true, slot: slot, semi: semi, touch: touch || 0}
        v.keys.push(key)
        // Seeking the whole track would also invalidate the asynchronous
        // vocal lease. Keep the saved cue for the whole-track mode only.
        const cue = v.vocal ? 0 : scKeyShiftCue
        if (cue >= 1 && cue <= 8) {
            const exists = scPadTranslator(base + "QuickCue" + cue + "Exists")
            const action = exists && exists.state && scPadTranslator(path + "Pads/Pad" + cue + "/Action")
            if (action && action.editable !== false) {
                key.cue = action
                key.cue.value = 1
            }
        }
        scKeyPlaySchedule()
        return key
    }

    function scKeyPlayUp(key) {
        const v = scKeyPlayVoices[key.slot]
        if (!v) return
        const i = v.keys.indexOf(key)
        if (i < 0) return
        v.keys.splice(i, 1)
        scKeyPlayReleaseCue(v, key)
        if (!scIsKeyShift(v.path) || !scKeyPlayOwned(v)) {
            scKeyPlayStop(v.path)
            return
        }
        // Only the newest held pad may retarget. Return through the stack, then to
        // the original key/lock. An early release of an older pad changes nothing.
        if (v.hold && i === v.keys.length) {
            const k = v.keys[i - 1]
            if ((!k && v.vocal) || !scKeyPlayTarget(v, k ? k.semi : v.base, true)) {
                scKeyPlayStop(v.path)
                return
            }
        }
        scKeyPlaySettle(v)
    }

    // The UI transmits a complete held mask, not a pair of momentary pulses. A
    // coalesced release cannot leave the previous pad stuck. See performance_key_screen.qml.
    property var scKeyPlayBridges: []
    property var scKeyPlaySeen: [0, 0, 0, 0]
    function scBindKeyPlay() {
        if (scKeyPlayBridges.length === 4) return
        const refs = []
        for (let d = 1; d <= 4; ++d) {
            const t = scPadTranslator("/GUI/Scripted/EngineXKeyPlayTouch" + d)
            if (!t) return
            refs.push(t)
            scKeyPlaySeen[d - 1] = Math.round(t.value * 1048576) // do not replay a previous GUI command on bind
        }
        scKeyPlayBridges = refs
    }
    readonly property int scKeyPlaySignal1: scKeyPlayBridges[0] ? Math.round(scKeyPlayBridges[0].value * 1048576) : 0
    readonly property int scKeyPlaySignal2: scKeyPlayBridges[1] ? Math.round(scKeyPlayBridges[1].value * 1048576) : 0
    readonly property int scKeyPlaySignal3: scKeyPlayBridges[2] ? Math.round(scKeyPlayBridges[2].value * 1048576) : 0
    readonly property int scKeyPlaySignal4: scKeyPlayBridges[3] ? Math.round(scKeyPlayBridges[3].value * 1048576) : 0
    onScKeyPlaySignal1Changed: scKeyPlayTouch(1, scKeyPlaySignal1)
    onScKeyPlaySignal2Changed: scKeyPlayTouch(2, scKeyPlaySignal2)
    onScKeyPlaySignal3Changed: scKeyPlayTouch(3, scKeyPlaySignal3)
    onScKeyPlaySignal4Changed: scKeyPlayTouch(4, scKeyPlaySignal4)
    function scKeyPlayTouch(d, word) {
        if (scKeyPlaySeen[d - 1] === word) return
        scKeyPlaySeen[d - 1] = word
        const path = "/Engine/Deck" + d + "/", index = (word >> 8) & 15
        if (!scKeyPlayActive || !scIsKeyShift(path)) return
        if (!!(word & 131072) !== scKeyPlayVocal || !!(word & 262144) !== scKeyPlayHold) return
        if (index === 9) { scKeyPlayReset(path); return }
        const v = scKeyPlayVoices[d - 1]
        if (v) {
            const keys = v.keys.slice()
            for (let i = 0; i < keys.length; ++i) {
                const n = keys[i].touch
                if (n && (n === index || !(word & (1 << (n - 1))))) scKeyPlayUp(keys[i])
            }
        }
        if (index > 0 && index <= 8 && (word & (1 << (index - 1)))) scKeyPlayDown(path, ((word >> 12) & 31) - 12, index)
    }
