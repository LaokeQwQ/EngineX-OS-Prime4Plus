    // PRIME 4+ Stem Relay. One explicit pair, one owner. Only stock Stems actions
    // are written; routing, faders, playback, the FX arm and other parts stay put.
    property var scRelaySession: null
    property int scRelaySerial: 0
    property bool scRelayLive: false

    function scRelayPartner(d) {
        const a = scGlobalConfig.scGuideA, b = scGlobalConfig.scGuideB
        if (!(a >= 1 && a <= 4 && b >= 1 && b <= 4) || a === b) return 0
        return d === a ? b : d === b ? a : 0
    }
    function scRelayJob(job, what, path) {
        if (!scStemsFx || !Config.device || Config.device.name !== "JC11S" || scGlobalConfig.scPerformanceReady === false) return job
        const gate = scPadTranslator("/GUI/Scripted/EngineXStemRollEnabled")
        const d = scDeckSlotFromPath(path) + 1, other = scRelayPartner(d)
        const k = ["VOCAL", "MELODY", "BASS", "DRUMS", "MASHUP"].indexOf(what)
        if (!gate || !gate.state || !other || k < 0) return job
        job.mode = "STEM_RELAY"
        job.relay = k + 1
        job.state = path + "Stems/" + ["Vocal", "Melody", "Bass", "Drums", "Vocal"][k] + "State"
        job.enabled = job.state
        job.light = ["#db63f5", "#ffac52", "#518bf6", "#20c9c4", "#f4d338"][k]
        job.text = k === 4 ? "VOC " + d + " + INST " + other : what + " → " + other
        return job
    }
    function scRelayHeld(path, job) {
        const h = scRelaySession
        return !!h && h.path === path && h.relay === job.relay && scRelayLive
    }
    function scRelayBusy(path, part) {
        // The Roll engine (including Key Play) numbers vocal/drums 0/2.
        const h = scRelaySession
        return !!h && (path === h.path || path === h.b.path) &&
               (h.relay === 5 || (part === 0 && h.relay === 1) || (part === 2 && h.relay === 4))
    }
    function scRelayPublish(h) {
        // Three bits for the pad, two for the deck, one for waiting on Quantize.
        const t = scPadTranslator("/GUI/Scripted/EngineXRelayHeld")
        if (t) t.value = h ? (h.a.slot * 8 + h.relay + (scRelayLive ? 0 : 32)) / 64 : 0
    }

    function scRelayDeck(d) {
        const path = "/Engine/Deck" + d + "/", mixer = "/Engine/Mixer/Channel" + d + "/"
        const get = suffix => scPadTranslator(path + suffix)
        const net = get("Track/TrackNetworkPath"), uri = get("Track/TrackUri")
        if (!(net && net.string) && !(uri && uri.string)) return null
        return { path: path, slot: d - 1, net: net, uri: uri, song: net && net.string, address: uri && uri.string,
                 mask: scStemsFxMask(path),
                 loaded: get("Track/SongLoaded"), loading: get("Track/SongLoading"), playing: get("PlayState"),
                 bpm: get("CurrentBPM"), beat: get("BeatNumber"),
                 touch: get("ExternalScratchWheelTouch"), platter: get("PlatterUserAction"),
                 line: scPadTranslator(mixer + "Line"), level: scPadTranslator(mixer + "Crossfader/PostCrossfadeLevel") }
    }
    function scRelaySame(d) {
        return !!d && d.loaded && d.loaded.state && d.loading && d.loading.state === false &&
               (d.net && d.net.string) === d.song && (d.uri && d.uri.string) === d.address
    }
    function scRelayReady(d) {
        return scRelaySame(d) && d.playing && d.playing.state && d.line && d.line.state === false &&
               d.level && d.level.value > 0.02 && d.level.value <= 1 &&
               !(d.touch && d.touch.state) && !(d.platter && d.platter.state) &&
               d.bpm && d.bpm.unnormalized > 0 && isFinite(d.bpm.unnormalized) &&
               d.beat && d.beat.unnormalized >= 0 && isFinite(d.beat.unnormalized)
    }
    function scRelaySynced(a, b) {
        if (!scRelayReady(a) || !scRelayReady(b) || Math.abs(a.bpm.unnormalized - b.bpm.unnormalized) > 0.5) return false
        const delta = a.beat.unnormalized - b.beat.unnormalized
        return Math.abs(delta - Math.round(delta)) <= 0.125
    }
    function scRelayFree(d, part) {
        if (d.mask && ((Math.round(d.mask.value * 16) >> (part - 1)) & 1)) return false
        if (part !== 1 && part !== 4) return true
        return !scStemRollSlots[d.slot * 2 + (part === 1 ? 0 : 1)]
    }
    function scRelayPlan(h, d) {
        // Snapshot only the requested parts. Mashup is the explicit exception:
        // this deck's vocal plus the other deck's instrumental, in either direction.
        const names = ["Vocal", "Melody", "Bass", "Drums"]
        for (let i = 0; i < 4; ++i) {
            if (h.relay !== 5 && h.relay !== i + 1) continue
            const base = d.path + "Stems/" + names[i], action = scPadTranslator(base)
            const ready = scPadTranslator(base + "State"), playing = scPadTranslator(base + "BackgroundActive")
            if (!ready || !ready.state || !playing || typeof playing.state !== "boolean" ||
                !action || action.editable === false || !scRelayFree(d, i + 1)) return false
            if (h.relay !== 5 && d === h.a && !playing.state) return false
            const want = h.relay === 5 ? (d === h.a) === (i === 0) : d === h.b
            h.rows.push({ d: d, part: i + 1, ready: ready, playing: playing, action: action,
                          before: playing.state, want: want, written: false })
        }
        return true
    }
    function scRelayIntact(h) {
        for (let i = 0; i < h.rows.length; ++i) {
            const r = h.rows[i]
            if (!r.ready || !r.ready.state || !r.playing || !r.action || r.action.editable === false ||
                r.playing.state !== (r.written ? r.want : r.before) || !scRelayFree(r.d, r.part)) return false
        }
        return true
    }
    function scRelayApply(h, restore) {
        // Enable first: do not cut the outgoing voice unless its replacement
        // is audible. The stock Action reports BackgroundActive synchronously,
        // as in scStemsFxWent. Never send a second toggle on a failed write.
        for (let pass = 0; pass < 2; ++pass) {
            for (let i = 0; i < h.rows.length; ++i) {
                const r = h.rows[i], on = restore ? r.before : r.want
                if (on !== (pass === 0) || r.before === r.want || (restore && !r.written)) continue
                try {
                    if (!scRelaySame(r.d) || !r.ready || !r.ready.state || !r.action ||
                        r.action.editable === false || !r.playing || r.playing.state !== !on ||
                        !scRelayFree(r.d, r.part)) {
                        if (restore) continue // user edit, a new effect or a replacement song owns it now
                        return false
                    }
                    r.action.state = true
                    if (!restore) {
                        if (r.playing.state !== on) return false
                        r.written = true
                    }
                } catch (e) {
                    if (!restore) return false
                }
            }
        }
        return true
    }

    // BeatNumber wraps every bar. A whole-bar jump on either deck therefore
    // looks like normal playback unless the source frames are checked too.
    function scRelayClock(d) {
        const c = { position: scPadTranslator(d.path + "Track/TrackPosition"),
                    rate: scPadTranslator(d.path + "Track/SampleRate"),
                    original: scPadTranslator(d.path + "OriginalBPM"),
                    beat: d.beat, last: d.beat.unnormalized, beats: 0, audio: 0, atEdge: false }
        return scRelayAdvance(c) ? c : null
    }
    function scRelayAdvance(c) {
        const frame = c.position && c.position.unnormalized
        const rate = c.rate && c.rate.value, tempo = c.original && c.original.unnormalized
        if (typeof frame !== "number" || !(frame >= 0 && isFinite(frame) &&
            rate > 0 && isFinite(rate) && tempo > 0 && isFinite(tempo))) return false
        const now = c.beat.unnormalized, elapsed = (now - c.last + 4) % 4
        const moved = c.frame === undefined ? 0 : (frame - c.frame) * tempo / (60 * rate)
        if (elapsed < 0 || elapsed > 0.5 || moved < -0.125 || moved > 0.75) return false
        c.last = now
        c.frame = frame
        c.beats += elapsed
        c.audio += moved
        // Planck posts position and beat separately. Allow one stale read to
        // catch up, but never switch on an unconfirmed or stopped clock.
        const skew = Math.abs(c.audio - c.beats)
        if (skew > 0.125) c.atEdge = false
        c.fresh = (moved > 0 || (elapsed > 0 && c.framesFirst)) && c.beats > 0 && skew <= 0.125
        c.framesFirst = moved > 0 && elapsed === 0
        return skew < 0.5
    }
    function scRelayDown(job, path, out) {
        if (!scStemsFx || scGlobalConfig.shift || scGlobalConfig.leftParameter || out.scRelay) return false
        const old = scRelaySession
        if (old) {
            if (old.latch && old.owner === out && old.path === path && old.relay === job.relay) scRelayCancel()
            return false
        }
        const d = scDeckSlotFromPath(path) + 1, other = scRelayPartner(d)
        const gate = scPadTranslator("/GUI/Scripted/EngineXStemRollEnabled")
        const q = scPadTranslator("/Engine/Master/QuantizeEnabled")
        if (!other || !gate || !gate.state || !q || typeof q.state !== "boolean" || !scIsCustomPads(path) || !(job.relay >= 1 && job.relay <= 5)) return false
        const h = { path: path, owner: out, relay: job.relay, latch: !!scGlobalConfig.scRelayLatch,
                    a: scRelayDeck(d), b: scRelayDeck(other), rows: [], gate: gate, q: q }
        if (!scRelaySynced(h.a, h.b) || !scRelayPlan(h, h.a) || !scRelayPlan(h, h.b)) return false
        h.grid = q.state ? scPadTranslator("/Client/Preferences/Profile/Application/QuantizeToGrid") : null
        h.step = q.state ? scStemRollGrid(h.grid) : 0
        const phase = h.step ? h.a.beat.unnormalized % h.step : 0
        h.left = phase <= Math.min(h.step / 2, 0.035 * h.a.bpm.unnormalized / 60) ? 0 : h.step - phase
        if (h.left > 0) {
            h.fromClock = scRelayClock(h.a)
            h.toClock = scRelayClock(h.b)
            if (!h.fromClock || !h.toClock) return false
            h.until = Date.now() + 300 + h.left * 60000 / h.a.bpm.unnormalized
        }
        h.id = ++scRelaySerial
        scRelaySession = h
        out.scRelayPath = path
        if (scRelaySession !== h) return false
        if (h.left > 0) scRelayPublish(h)
        else scRelayStart(h)
        if (scRelaySession !== h) return false
        out.scRelay = h.id // a late release must not affect a later hold
        return true
    }
    function scRelayStart(h) {
        if (!scRelayApply(h, false) || !scRelayIntact(h)) { scRelayCancel(); return }
        scRelayLive = true
        scRelayPublish(h)
    }
    function scRelayUp(id) {
        const h = scRelaySession
        if (h && h.id === id && !h.latch) scRelayCancel()
    }
    function scRelayModeChanged() {
        if (scRelaySession && !scIsCustomPads(scRelaySession.path)) scRelayCancel()
    }
    function scRelayCancel(owner) {
        const h = scRelaySession
        if (!h || (owner && h.owner !== owner)) return
        scRelaySession = null
        scRelayLive = false
        if (h.owner) h.owner.scRelayPath = ""
        scRelayPublish(null)
        scRelayApply(h, true)
    }
    function scRelayTick() {
        const h = scRelaySession
        if (!h) return
        if (!h.owner || !scStemsFx || !h.gate || !h.gate.state || !scIsCustomPads(h.path) ||
            h.latch !== !!scGlobalConfig.scRelayLatch || scRelayPartner(h.a.slot + 1) !== h.b.slot + 1 ||
            !scRelaySynced(h.a, h.b) || !scRelayIntact(h)) { scRelayCancel(); return }
        if (scRelayLive) return
        // Follow actual grid motion, not a guessed milliseconds timer. Fail
        // closed on a seek, a stall, a late wakeup or a quantize change.
        if (Date.now() > h.until || !h.q || !h.q.state || h.step !== scStemRollGrid(h.grid) ||
            !scRelayAdvance(h.fromClock) || !scRelayAdvance(h.toClock)) {
            scRelayCancel()
            return
        }
        const left = h.left - h.fromClock.beats
        if (left < -Math.min(h.step / 2, 0.125)) scRelayCancel()
        else if (left <= 0.0001) {
            if (h.fromClock.fresh) h.fromClock.atEdge = true
            if (h.toClock.fresh) h.toClock.atEdge = true
            if (h.fromClock.atEdge && h.toClock.atEdge) scRelayStart(h)
        }
    }
    // Loading the same song again can leave its URI unchanged. Catch the
    // transition itself, independently of the slower watchdog for live holds.
    Connections {
        target: scGlobalConfig.scRelaySession ? scGlobalConfig.scRelaySession.a.loading : null
        ignoreUnknownSignals: true
        function onStateChanged() { if (target && target.state) scGlobalConfig.scRelayCancel() }
    }
    Connections {
        target: scGlobalConfig.scRelaySession ? scGlobalConfig.scRelaySession.b.loading : null
        ignoreUnknownSignals: true
        function onStateChanged() { if (target && target.state) scGlobalConfig.scRelayCancel() }
    }
    Timer {
        interval: scGlobalConfig.scRelayLive ? 80 : 16
        repeat: true
        running: !!scGlobalConfig.scRelaySession
        onTriggered: scGlobalConfig.scRelayTick()
    }
