// Sandbox only, replaces QmlWarnings.qml (layer-switch-sandbox.sh). Loads and plays every deck,
// then toggles the deck layers and logs when each toggle starts; the fixture logs every frame.
import QtQuick
import QtQuick.Window
import Planck
Item {
    id: probe
    visible: false
    readonly property bool playTest: @PLAY@
    property int target: 0
    function activeLeft() { return Number(tr("/GUI/Decks/DeckLeft/ActiveDeck").string) }
    function transport(d, name) { return tr("/Engine/Deck" + d + "/" + name) }
    function playStep(now) {
        const toggle = run % 2 === 0
        if (stage === 3) {
            if (run === runs * 2) { log("DONE|PASS"); stage = 9; return }
            target = toggle ? 4 - activeLeft() : activeLeft()
            transport(target, "Play").state = false
            waitUntil = now + 1300
            stage = 4
        } else if (stage === 4) {
            if (transport(target, "PlayState").state || !transport(4 - target, "PlayState").state)
                throw new Error("invalid starting transport " + target)
            playheadBefore = transport(target, "Track/TrackPosition").unnormalized
            const layer = layerTr()
            const start = Date.now()
            if (toggle) layer.state = !layer.state
            const d = activeLeft()
            const action = transport(d, "Play")
            const press = Date.now()
            action.state = true
            const end = Date.now()
            if (d !== target) throw new Error("wrong immediate Play deck " + d)
            log("ACTION|" + run + "|" + d + "|" + start + "|" + press + "|" + end)
            waitUntil = end + 550
            stage = 5
        } else if (stage === 5) {
            if (!transport(target, "PlayState").state || !transport(4 - target, "PlayState").state ||
                    !(transport(target, "Track/TrackPosition").unnormalized > playheadBefore))
                throw new Error("Play did not advance " + target)
            checkPair()
            run++; stage = 3
        }
    }
    readonly property bool rapid: @RAPID@
    readonly property bool cold: @COLD@
    property real playheadBefore: 0
    property string pathBefore: ""
    readonly property int runs: @RUNS@
    readonly property bool load: @LOAD@ // false: empty decks (a model whose audio the sandbox cannot fake)
    readonly property bool census: @CENSUS@ // list the objects each toggle creates (not for timing)
    readonly property string mode: "@MODE@"
    property var seen: null
    readonly property bool player: Config.device.isPlayer
    readonly property int decks: mode === "4d" ? 4 : mode === "2d" ? 2 : (player ? 2 : 4)
    property int stage: 0
    property int deck: 1
    property int modeIdx: 0
    property int run: 0
    property int globalRun: 0
    property real waitUntil: Date.now() + 15000
    property real deadline: 0
    property real t0: 0
    property real tPre: 0
    property real cpuPre: 0
    property real cpu0: 0
    readonly property var modes2d: [
        { name: "single_legacy", layout: 0, proxy: false, pads: true },
        { name: "single_proxy",  layout: 0, proxy: true,  pads: true },
        { name: "split_legacy",  layout: 1, proxy: false, pads: true },
        { name: "split_proxy",   layout: 1, proxy: true,  pads: true },
        { name: "grouped_legacy",layout: 2, proxy: false, pads: true }
    ]
    readonly property var modes4d: [
        { name: "grouped_4d_legacy", dcIdx: 1, wcIdx: 1, proxy: false, pads: true },
        { name: "grouped_4d_proxy",  dcIdx: 1, wcIdx: 1, proxy: true,  pads: true },
        { name: "twodeck_4d_proxy",  dcIdx: 0, wcIdx: 0, proxy: true,  pads: true }
    ]
    function trackUrl(d) {
        return mode === "default"
            ? "file:///data/music/t" + d + ".wav"
            : "file:///data/music/Very_Long_Artist_And_Track_Title_For_ScrollableWrapper_Overflow_Test_Deck_" + d + ".wav"
    }
    function activeModes() { return mode === "4d" ? modes4d : mode === "2d" ? modes2d : [] }
    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function log(s) { console.warn("LSW " + s + "|") }
    // CPU time of this (GUI) thread in ms: the switch's QML work, apart from the llvmpipe frames.
    function cpu() {
        const x = new XMLHttpRequest()
        x.open("GET", "file:///proc/thread-self/schedstat", false); x.send()
        return Number(x.responseText.split(" ")[0]) / 1e6
    }
    function side() { return player ? "" : run % 2 ? "Right" : "Left" }
    function layerTr() { return tr("/GUI/Decks/Deck" + (mode === "4d" ? "Left" : side()) + "/Layer") }
    function snapshot() {
        const all = new Map(), stack = [probe.Window.window.contentItem]
        while (stack.length) {
            const o = stack.pop(), key = String(o)
            if (!o || all.has(key)) continue
            all.set(key, key.replace(/_QML(TYPE)?_\d+/, "").replace(/\(0x[0-9a-f]+.*$/, ""))
            const kids = o.data || o.children
            for (let i = 0; kids && i < kids.length; i++) stack.push(kids[i])
        }
        return all
    }
    function created(before, after) {
        const n = {}
        for (const [k, t] of after) if (!before.has(k)) n[t] = (n[t] || 0) + 1
        return Object.entries(n).sort((a, b) => b[1] - a[1]).map(e => e[0] + "=" + e[1]).join(",")
    }
    // Verify the visible deck identities after relayout. Timing alone cannot
    // detect a fast switch that put the left layer in the right column.
    function checkPair() {
        const items = [probe.Window.window.contentItem], pair = [], waves = []
        while (items.length) {
            const o = items.pop()
            if (!o || !o.visible || !o.opacity) continue
            if (o.objectName === "WaveformLoader" && o.deckData && o.item && o.height > 0 && o.width > 0)
                waves.push({d: o.deckData.deckIndex, y: o.mapToItem(probe.Window.window.contentItem, 0, 0).y})
            if (o.objectName === "Deck" && o.deckData)
                pair.push({d: o.deckIndex, x: o.mapToItem(probe.Window.window.contentItem, 0, 0).x, enabled: o.enabled})
            for (let i = 0; o.children && i < o.children.length; i++) items.push(o.children[i])
        }
        pair.sort((a, b) => a.x - b.x)
        const left = layerTr().state ? 3 : 1
        if (pair.length !== 2 || pair[0].d !== left || pair[1].d !== 2 ||
                !pair[0].enabled || !pair[1].enabled || pair[0].x >= pair[1].x)
            throw new Error("incorrect JP07 deck columns: " + JSON.stringify(pair))
        waves.sort((a, b) => a.y - b.y)
        if (waves.length !== 2 || waves[0].d !== left || waves[1].d !== 2 || waves[0].y >= waves[1].y)
            throw new Error("incorrect JP07 waveforms: " + JSON.stringify(waves))
        log("PAIR|" + left + "|2")
    }
    function dismiss(o) {
        if (!o) return
        if ((o.objectName === "DismissButton" || o.objectName === "NextButton") && typeof o.clicked === "function") o.clicked()
        for (let i = 0; o.children && i < o.children.length; i++) dismiss(o.children[i])
    }
    function closeFirstRun() {
        const v = PlanckGUI.views
        if (v.onBoardingController) v.onBoardingController.close()
        if (v.prompts && typeof v.prompts.drop === "function") v.prompts.drop("StemsDownload")
        if (v.sourceScreenView && typeof v.sourceScreenView.close === "function") v.sourceScreenView.close()
        for (const path of ["/GUI/ShowWifiView", "/GUI/ShowBrowseView"]) { const t = tr(path); if (t) t.state = false }
        const close = tr("/GUI/CloseDialogs"); if (close) close.state = true
        dismiss(probe.Window.window && probe.Window.window.contentItem)
    }
    Timer {
        interval: rapid ? 16 : 100; running: true; repeat: true
        onTriggered: {
            if (Date.now() < probe.waitUntil) return
            try { probe.step(Date.now()) } catch (e) { probe.log("ERROR|" + e); running = false }
        }
    }
    function step(now) {
        const pvc = PlanckGUI.views.performanceViewController
        const dc = pvc && pvc.deckController
        const lc = pvc && pvc.layoutController
        const wc = pvc && pvc.waveformController
        if (stage === 0) {
            closeFirstRun()
            if (mode === "2d") { const showB = tr("/GUI/ShowLayerB"); if (showB && !showB.state) showB.state = true }
            log("CONFIG|" + Config.device.name + "|mode=" + mode + "|player=" + player + "|fourDeckMode=" +
                (PlanckGUI.views.layoutObserver && PlanckGUI.views.layoutObserver.fourDeckMode))
            stage = load ? 1 : (mode === "default" ? 3 : 6); deadline = now + 120000
            if (load) tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + deck).url = trackUrl(deck)
        } else if (stage === 1) {
            if (!tr("/Engine/Deck" + deck + "/Track/SongLoaded").state) {
                if (now > deadline) throw new Error("deck " + deck + " did not load")
                return
            }
            log("LOADED|" + deck)
            if (deck < decks) {
                deck++; deadline = now + 120000
                tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + deck).url = trackUrl(deck)
                return
            }
            for (let d = 1; d <= decks; d++) tr("/Engine/Deck" + d + "/Play").state = true
            closeFirstRun()
            stage = 2; waitUntil = now + (mode === "default" ? 20000 : 5000) // analysis and waveforms settle while playing
        } else if (stage === 2) {
            for (let d = 1; d <= decks; d++) {
                const playing = tr("/Engine/Deck" + d + "/PlayState").state
                log("PLAY|" + d + "|" + playing + "|" + tr("/Engine/Deck" + d + "/Track/TrackPosition").unnormalized)
                if (!playing) throw new Error("deck " + d + " is not playing")
            }
            if (playTest) modeIdx = 2
            stage = mode === "default" ? 3 : 6
        } else if (stage === 6) {
            const ms = activeModes()
            if (modeIdx >= ms.length) { log("DONE|PASS"); stage = 9; return }
            const m = ms[modeIdx]
            if (mode === "2d") {
                const lt = layerTr(); if (lt && lt.index !== 0) lt.incValue(0, 1, 0, true)
                if (lc && lc.layoutSetting) lc.layoutSetting.setCurrentIndex(m.layout)
                if (dc) dc.useLayoutProxyDeck = m.proxy
            } else {
                if (dc && dc.deckCountSetting) dc.deckCountSetting.setCurrentIndex(m.dcIdx)
                if (wc && wc.waveformCountSetting) wc.waveformCountSetting.setCurrentIndex(m.wcIdx)
                if (dc) dc.useLayoutProxyDeck = m.proxy
                const tL = tr("/GUI/Decks/DeckLeft/Layer"); if (tL && tL.state) tL.state = false
                const tR = tr("/GUI/Decks/DeckRight/Layer"); if (tR && tR.state) tR.state = false
            }
            const pt = tr("/GUI/PadsViewEnabled"); if (pt) pt.state = m.pads
            run = 0; stage = 3; waitUntil = now + 2000
        } else if (playTest) {
            playStep(now)
        } else if (stage === 3) { // a quiet second before each toggle is the reference
            if (mode === "default") {
                if (run === runs) { log("DONE|PASS"); stage = 9; return }
            } else {
                const ms = activeModes()
                if (run === 0) {
                    const m = ms[modeIdx]
                    log("MODE|" + m.name + "|lt=" + (lc ? lc.layoutType : -1) + "|proxy=" + (dc ? dc.useLayoutProxyDeck : "na") +
                        "|pads=" + !!(pvc && pvc.padViewController && pvc.padViewController.visible))
                }
                if (run >= runs) { modeIdx++; stage = 6; waitUntil = now + 400; return }
            }
            if (cold && run === 0) {
                tr("/Engine/Deck3/Play").state = false
                stage = 7; waitUntil = now + 400
                return
            }
            tPre = Date.now(); cpuPre = cpu(); stage = 4; waitUntil = now + (rapid ? 0 : 1000)
        } else if (stage === 7) {
            if (tr("/Engine/Deck3/PlayState").state) throw new Error("Deck 3 still playing")
            pathBefore = tr("/Engine/Deck3/Track/TrackNetworkPath").string
            playheadBefore = tr("/Engine/Deck1/Track/TrackPosition").unnormalized
            tPre = Date.now(); cpuPre = cpu()
            tr("/Client/Librarian/AddToDatabaseAndLoadToDeck3").url = "file:///data/music/load-" + modeIdx + ".wav"
            stage = 4; waitUntil = now + 100
        } else if (stage === 4) {
            if (cold && run === 0) log("LOAD|" + modeIdx + "|elapsed=" + (now - tPre))
            const t = layerTr()
            const is4d = mode === "4d"
            const before = is4d ? (t.state ? 1 : 0) : t.index
            if (census) seen = snapshot()
            cpu0 = cpu(); cpuPre = cpu0 - cpuPre
            t0 = Date.now(); tPre = t0 - tPre
            if (player && !is4d) t.incValue(0, 1, 0, true); else t.state = !t.state
            const set = Date.now() - t0, cpuSet = cpu() - cpu0
            const afterIdx = is4d ? (t.state ? 1 : 0) : t.index
            // Check control routing synchronously, before a frame or timer can hide a late handoff.
            if (is4d && Config.device.name === "JP07") {
                const left = Number(tr("/GUI/Decks/DeckLeft/ActiveDeck").string)
                const right = Number(tr("/GUI/Decks/DeckRight/ActiveDeck").string)
                if (before === afterIdx || left !== (afterIdx ? 3 : 1) || right !== 2)
                    throw new Error("late or incorrect layer routing: " + left + "/" + right)
                log("ROUTE|" + left + "|" + right)
            }
            const tag = mode === "default" ? (side() || "Deck") : activeModes()[modeIdx].name
            const idx = mode === "default" ? run : globalRun
            log("T0|" + idx + "|" + tag + "|" + t0 + "|set=" + set + "|from=" + before + "|to=" + afterIdx + "|cpuset=" + Math.round(cpuSet))
            stage = 5; waitUntil = t0 + (rapid ? 1 : 1000)
        } else if (stage === 5) {
            if (cold && run === 0) {
                const delta = tr("/Engine/Deck1/Track/TrackPosition").unnormalized - playheadBefore
                const path = tr("/Engine/Deck3/Track/TrackNetworkPath").string
                if (!(delta > 0) || !tr("/Engine/Deck1/PlayState").state) throw new Error("Deck 1 stopped")
                if (!tr("/Engine/Deck3/Track/SongLoaded").state || !path || path === pathBefore) {
                    if (now - t0 < 8000) return
                    throw new Error("Deck 3 did not change tracks")
                }
                log("ADVANCE|" + modeIdx + "|delta=" + delta)
            }
            // GUI CPU in the second after the toggle, less the reference second's (scaled to length).
            const post = cpu() - cpu0, span = Date.now() - t0
            const idx = mode === "default" ? run : globalRun
            log("GUI|" + idx + "|extra=" + Math.round(post - cpuPre * span / tPre) + "|post=" + Math.round(post) + "|pre=" + Math.round(cpuPre * span / tPre))
            if (census) { const after = snapshot(); log("NEW|" + idx + "|" + created(seen, after)); log("GONE|" + idx + "|" + created(after, seen)) }
            if (mode === "4d" && Config.device.name === "JP07" && activeModes()[modeIdx].name === "twodeck_4d_proxy") checkPair()
            run++; globalRun++; stage = 3; waitUntil = now + (rapid ? 0 : 1000)
        }
    }
}
