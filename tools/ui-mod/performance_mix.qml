    // One local feed serves Mix Memory, gig markers and the deck assistants.
    // Artwork delegates query a shared index, never a timer or a per-row XHR.
    property var scGigIndex: ({})
    property double scGigRevision: 0
    property var scMixRequest: null
    property double scMixSent: 0
    property bool scMixMoving: false
    property bool scMixLoaded: false
    property bool scMixPosted: false

    // BEGIN mix functions
    function scGigName(s, limit) {
        const text = root.scMixLabel(s, limit).toLowerCase().replace(/\s+/g, " ")
        return text.normalize ? text.normalize("NFC") : text
    }
    function scGigBase(name) {
        return name.replace(/(?:\s*[\[(]|\s+[-–—]\s+)[^\[\]()]*\b(?:remix|mix|edit|extended|version|bootleg|dub|instrumental|acapella|rework|remaster(?:ed)?)\b[^\[\]()]*[\])]?$/i, "").trim() || name
    }
    function scGigUpdate(data) {
        if (!root.scGigMemory || !Array.isArray(data.names) || !data.rev) return
        const next = {}
        for (let i = 0; i < data.names.length; ++i) {
            const row = data.names[i]
            const t = root.scGigName(root.scPlainTitle(row[0]), 160), a = root.scGigName(row[1], 112)
            if (!t || !a) continue
            next["t:" + a + "\x1f" + t] = true
            next["b:" + a + "\x1f" + root.scGigBase(t)] = true
            if (i < 6) next["a:" + a] = true
        }
        root.scGigIndex = next
        root.scGigRevision = data.rev
    }
    function scGigMark(title, artist) {
        if (!root.scGigMemory || !root.scGigRevision || !title || !artist) return 0
        const idx = root.scGigIndex, a = root.scGigName(artist, 112), t = root.scGigName(root.scPlainTitle(title), 160)
        if (!a || !t) return 0
        if (idx["t:" + a + "\x1f" + t]) return 1
        if (idx["b:" + a + "\x1f" + root.scGigBase(t)]) return 2
        return idx["a:" + a] ? 3 : 0
    }
    function scMixLabel(text, limit) {
        const s = String(text || "").trim()
        if (!s || /:\/\/|^\/|[\\\x00-\x1f]/.test(s) || (s.indexOf("=") >= 0 &&
            /[?#]|(?:token|secret|key|signature|password|auth)\s*=/i.test(s))) return ""
        // Match Go's UTF-8 byte budget on both loaded and browsed tags.
        // Short labels never need to walk their UTF-16 code units.
        if (s.length * 3 <= limit) return s
        let bytes = 0
        for (let i = 0; i < s.length; ++i) {
            const code = s.charCodeAt(i)
            const pair = code >= 0xd800 && code <= 0xdbff &&
                         s.charCodeAt(i + 1) >= 0xdc00 && s.charCodeAt(i + 1) <= 0xdfff
            bytes += code < 128 ? 1 : code < 2048 ? 2 : pair ? 4 : 3
            if (bytes > limit) return s.slice(0, i).trim()
            if (pair) ++i
        }
        return s
    }
    // 5.4 uses both trackId=7 and trackId=7%20<library UUID>. A
    // translator can instead carry a universal ID: the high bits are
    // a device slot, never part of the local Track.id.
    function scMixTrackId(d, uri) {
        if (/^streaming:\/\//i.test(uri)) return 0
        const q = uri.indexOf("?")
        const query = q < 0 ? "" : uri.substring(q).split("#", 1)[0]
        const track = /[?&]trackId=([^&]*)/i.exec(query)
        if (track) {
            const id = /^([1-9][0-9]{0,15})(?:(?:%20| )([0-9A-Za-z-]{1,64}))?$/.exec(track[1])
            if (!id || Number(id[1]) > 9007199254740991) return 0
            if (id[2]) {
                const db = /[?&]databaseUuid=([0-9A-Za-z-]{1,64})(?:&|$)/i.exec(query)
                if (!db || db[1].toLowerCase() !== id[2].toLowerCase()) return 0
            }
            return Number(id[1])
        }
        const p = root.scTr("/Engine/Deck" + d + "/Track/TrackId")
        const raw = p && p.string ? /^([1-9][0-9]{0,15})(?!\d)/.exec(String(p.string)) : null
        return raw && Number(raw[1]) <= 9007199254740991 ? Number(raw[1]) % 281474976710656 : 0
    }
    // Match the auto-renderer's choice of source; no raw streaming URL,
    // provider metadata or query parameters cross the mix feed.
    function scMixStreamId(uri, net) {
        const source = /^streaming:\/\//i.test(uri) ? uri : net
        const id = /^streaming:\/\/TIDAL\/Track\/([1-9][0-9]{0,15})$/i.exec(source)
        return id && Number(id[1]) <= 9007199254740991 ? Number(id[1]) : 0
    }
    function scMixSample(d) {
        if (!root.scRemoteLocal(d) || root.scShadowHeldBy(d)) return null
        // Empty decks need just two cached flags. Do not force the much
        // larger Shadow (including cue properties) cache on a cold boot.
        const deck = "/Engine/Deck" + d
        const song = root.scTr(deck + "/Track/SongLoaded"), loading = root.scTr(deck + "/Track/SongLoading")
        if (!(song && song.state) && !(loading && loading.state)) return null
        const g = root.scShadowProperties(d)
        const channel = "/Engine/Mixer/Channel" + d
        const level = root.scHasMixer ? root.scTr(channel + "/Crossfader/PostCrossfadeLevel") : null
        const line = root.scTr(channel + "/Line")
        if (line && line.state) return null
        const playing = !!g.play.state, sr = Number(g.rate.value)
        const preview = root.scTr(deck + "/Track/CueAction")
        // PlayState stays false for headphone cue. Require a real level
        // after both faders, not an assumed-on channel on missing data.
        const up = !!level && root.scHintAudible(true, Number(level.value), false, true)
        const loaded = !!g.loaded.state && !g.loading.state
        let bpm = g.original.unnormalized || 0, current = g.current.unnormalized || 0
        if (g.analyzed.state === false && (bpm === 120 || (!bpm && current === 120))) {
            bpm = parseFloat((g.metaBpm.string || "").replace(",", ".")) || 0
            current = 0
        }
        // Extract local library IDs, not the URI. Never send a stream URL,
        // its query, or a recording's filename, even to the loopback API.
        const uri = loaded ? (g.uri.string || "") : "", net = loaded ? (g.net.string || "") : ""
        const stream = /^streaming:\/\//i.test(uri) || /^streaming:\/\//i.test(net)
        const id = loaded ? root.scMixTrackId(d, uri) : 0
        const query = uri.indexOf("?") < 0 ? "" : uri.substring(uri.indexOf("?")).split("#", 1)[0]
        const conflict = !id && /[?&]trackId=/i.test(query)
        const uuid = stream || conflict ? null : /[?&]databaseUuid=([0-9A-Za-z-]{1,64})(?:&|$)/i.exec(query)
        const out = {
            deck: d, playing: playing, cue: !!preview && Number(preview.value) > 0, audible: up && loaded && sr > 0,
            songLoading: !!g.loading.state, scratch: !!(g.touch.state || g.platterTouch.state),
            loop: !!g.loop.state, slip: !!g.slip.state, stems: !!g.stemmed.state,
            title: root.scMixLabel(root.scPlainTitle(g.title.string || g.trackName.string || ""), 160),
            artist: root.scMixLabel(g.artist.string, 112),
            keyName: root.scMixLabel(g.currentKey.string, 24),
            keyOffset: Math.round(g.keyOffset.unnormalized || 0),
            positionMs: sr > 0 ? Math.round((g.position.unnormalized || 0) * 1000 / sr) : 0,
            durationMs: sr > 0 ? Math.round((g.length.unnormalized || 0) * 1000 / sr) : 0,
            pitch: parseFloat(g.shown.string) || 0, bpm: bpm, currentBpm: current,
            trackId: id, uuid: uuid ? uuid[1] : ""
        }
        // The guide requires an analyzed deck even when the mix log can use a tag BPM.
        if (loaded && !g.analyzed.state) out.unanalyzed = true
        if (loaded && g.stemmed.state) out.fileStems = true
        if (stream) {
            const streamId = root.scMixStreamId(uri, net)
            if (streamId) out.streamId = streamId
        }
        if (!stream && !conflict && net.length <= 1024 && /^net:\/\/[{}0-9a-f-]+\/[^/?#]+\/[^?#]+$/i.test(net) &&
            !/[\\\r\n]|(?:token|secret|key|signature|password|auth)\s*=/i.test(net)) out.net = net
        if (loaded && (root.scMixMemory || root.scGigMemory || root.scVocalRadar)) {
            const names = ["Vocal", "Melody", "Bass", "Drums"]
            let ready = true, mask = 0, vocalMuted = false
            for (let i = 0; i < names.length; ++i) {
                const prefix = deck + "/Stems/" + names[i]
                const has = root.scTr(prefix + "State")
                const active = has && has.state ? root.scTr(prefix + "BackgroundActive") : null
                if (!active) { ready = false; break }
                if (active.state) mask |= 1 << i
                else if (i === 0) vocalMuted = true
            }
            // Do not invent a complete parts mask when only Vocal is known.
            if (!ready && vocalMuted) out.vocalMuted = true
            if (ready) {
                out.stems = true
                out.parts = mask
                if (root.scMixMemory && playing) {
                    const fx = root.scStemsFxOutProp(d), echo = fx ? Math.round(fx.value * 16) & 15 : 0
                    if (echo) out.fx = "Echo " + echo
                    const prop = root.scTr("/GUI/Scripted/EngineXStemRollHeld" + d)
                    const word = prop ? Math.round(prop.value * 4096) : 0
                    const v = word & 63, drums = (word >> 6) & 63
                    if (v || drums) out.roll = ((v ? "V1/" + v : "") + (drums ? " D1/" + drums : "")).trim()
                }
            }
        }
        return out
    }
    function scMixTick() {
        const at = Date.now()
        if (!root.scGigMemory && root.scGigRevision) {
            root.scGigRevision = 0
            root.scGigIndex = {}
            root.scMixPosted = false
        }
        if (root.scMixRequest) {
            if (at >= root.scMixSent && at - root.scMixSent < 3000) return
            const old = root.scMixRequest
            root.scMixRequest = null
            old.abort()
        }
        const decks = []
        let moving = false
        for (let i = 1; i <= 4; ++i) {
            const deck = root.scMixSample(i)
            if (!deck) continue
            moving = moving || deck.playing || deck.songLoading
            decks.push(deck)
        }
        root.scMixMoving = moving
        if (!decks.length && !root.scMixLoaded && root.scMixPosted &&
            (!root.scGigMemory || (root.scGigRevision && at >= root.scMixSent && at - root.scMixSent < 5000))) return
        const data = {at: at, decks: decks, mix: root.scMixMemory, gig: root.scGigMemory, rev: root.scGigRevision}
        if (data.mix && moving) {
            const rec = Planck.recordingViewController
            if (rec && rec.state === RecordingViewStateController.Recording) {
                const time = root.scTr("/Engine/Mixer/Recorder/RecordTime")
                if (time && /^\d+:\d\d(?::\d\d)?$/.test(time.string)) data.recordingMs = Math.round(root.scRecSeconds() * 1000)
            }
        }
        const x = new XMLHttpRequest()
        root.scMixRequest = x
        root.scMixSent = at
        x.onreadystatechange = function() {
            if (x.readyState !== 4 || x !== root.scMixRequest) return
            root.scMixRequest = null
            if (x.status !== 200) return
            root.scMixLoaded = decks.length > 0
            root.scMixPosted = true
            if (!root.scGigMemory || !data.gig) return
            try { root.scGigUpdate(JSON.parse(x.responseText)) } catch (e) {}
        }
        x.open("POST", "http://127.0.0.1:8080/v1/enginex/performance/mix/feed", true)
        x.setRequestHeader("Content-Type", "application/json")
        x.send(JSON.stringify(data))
    }
    // END mix functions
    Timer {
        interval: root.scMixMoving ? 500 : 1500
        running: root.scUiLoaded && root.scBoard === "JC11S"
        repeat: true
        onTriggered: root.scMixTick()
    }
