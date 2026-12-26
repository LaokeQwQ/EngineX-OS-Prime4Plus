    // T7: local screen consent and the stock native profile loader.
    property var scCopyState: ({peers: [], nativeTypes: {}, operation: {}})
    property var scCopyRequests: []
    property bool scCopyStatusBusy: false
    property bool scCopyPeerBusy: false
    property bool scCopyPreviewAsked: false
    property string scCopySeenIncoming: ""
    property string scCopySeenDone: ""
    property string scCopyNativeID: ""
    property int scCopyLoadStage: 0
    property double scCopyLoadDeadline: 0
    property bool scCopyUSBLoading: false
    property bool scCopyAutoUSB: false
    property bool scCopyReturning: false
    property double scCopyReturnUntil: 0
    property string scCopySaveDrive: ""
    property string scCopyClearedUSBID: ""
    property double scCopyLoadStarted: 0
    // #205: saved views and MIDI mappings, ticked in the summary before the copy; off until the DJ ticks them.
    property bool scCopyViews: false
    property bool scCopyMidi: false
    property int scCopyViewsFound: 0
    property int scCopyMidiFound: 0
    readonly property Component scCopyExtrasBox: scCopyExtrasChecks
    Component {
        id: scCopyExtrasChecks
        Row { // side by side: the summary above already takes most of the screen
            spacing: 48
            visible: root.scCopyViewsFound > 0 || root.scCopyMidiFound > 0
            CheckBox {
                objectName: "EngineX_CopyViews"
                visible: root.scCopyViewsFound > 0
                height: 56
                indicator.width: 32
                indicator.height: 32
                text: root.scT("Saved views")
                font: Style.fontH2
                checked: root.scCopyViews
                onToggled: root.scCopyViews = checked
                contentItem: Text {
                    text: parent.text
                    font: parent.font
                    color: Style.font01Color
                    verticalAlignment: Text.AlignVCenter
                    leftPadding: parent.indicator.width + parent.spacing
                }
            }
            CheckBox {
                objectName: "EngineX_CopyMidi"
                visible: root.scCopyMidiFound > 0
                height: 56
                indicator.width: 32
                indicator.height: 32
                text: root.scT("MIDI mappings")
                font: Style.fontH2
                checked: root.scCopyMidi
                onToggled: root.scCopyMidi = checked
                contentItem: Text {
                    text: parent.text
                    font: parent.font
                    color: Style.font01Color
                    verticalAlignment: Text.AlignVCenter
                    leftPadding: parent.indicator.width + parent.spacing
                }
            }
        }
    }
    function scCopyOfferExtras(preview) {
        scCopyViews = false
        scCopyMidi = false
        scCopyViewsFound = preview && preview.views ? preview.views : 0
        scCopyMidiFound = preview && preview.midi ? preview.midi : 0
    }
    property var scShareState: ({peers: [], undo: false, lastCopy: null})
    property bool scShareStatusBusy: false
    property bool scShareBusy: false
    property string scCopyLastRaw: ""
    property string scShareLastRaw: ""
    readonly property bool scCopyPollActive: !!(
        scCopyLoadStage > 0 ||
        scCopyUSBLoading ||
        scCopyReturning ||
        scCopyPeerBusy ||
        scShareBusy ||
        (scCopyState && (scCopyState.incoming || scCopyState.outgoing || scCopyState.received ||
            (scCopyState.operation && scCopyState.operation.phase && scCopyState.operation.phase !== "idle" && scCopyState.operation.phase !== "done" && scCopyState.operation.phase !== "failed"))) ||
        (typeof PlanckGUI !== "undefined" && PlanckGUI.views && PlanckGUI.views.controlCenter && PlanckGUI.views.controlCenter.isOpen)
    )
    onScCopyPollActiveChanged: if (scCopyPollActive && (typeof root === "undefined" || !root || root.scPerformanceMode !== "ultra" || scCopyUSBLoading || scCopyLoadStage > 0)) scCopyPoll()
    Repeater {
        id: scCopySources
        model: Planck.librarianController ? Planck.librarianController.browserSourceControllerPtr().connectedSourceModel() : null
        delegate: Item { property string label: String(model.name || "") }
    }
    function scCopyEscape(text) {
        return String(text || "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/\n/g, "<br>")
    }
    function scCopyNotice(message) {
        PlanckGUI.views.prompts.post({title: scT("Settings copy"), message: scCopyEscape(scT(message)), options: [{text: scT("OK"), role: Prompt.AcceptRole}]})
    }
    function scCopyRequest(action, fields, done) {
        const x = new XMLHttpRequest()
        const request = {x: x, at: Date.now(), done: false, callback: done}
        scCopyRequests.push(request)
        x.onreadystatechange = function() {
            if (x.readyState !== 4 || request.done) return
            request.done = true
            let value = null
            try { value = JSON.parse(x.responseText) } catch (e) {}
            if (done) done(x.status === 200 ? value : null, value && value.error ? String(value.error) : scT("Settings request failed"), x.responseText)
        }
        x.open(action ? "POST" : "GET", "http://127.0.0.1:8080/v1/enginex/settings-copy")
        if (action) {
            x.setRequestHeader("Content-Type", "application/json")
            x.setRequestHeader("Authorization", "Bearer " + root.scAccessCode)
            const body = fields || {}; body.action = action
            x.send(JSON.stringify(body))
        } else x.send()
    }
    function scCopyCapture() {
        const values = {}, entries = {}, types = scCopyState.nativeTypes || {}
        const motor = Config.device.hasMotorizedPlatters === true
        for (const key of Object.keys(types)) {
            if (!motor && ["MotorizedPlatterTorque", "TrackSpeed", "TurntableMode"].indexOf(key) >= 0) continue
            const p = Planck.getProperty("/Client/Preferences/Profile/Application/" + key)
            if (!p || !p.translator) continue
            const t = p.translator, kind = types[key]
            if (kind === 1) { values[key] = {type: 1, state: !!t.state}; entries[key] = [] }
            else if (kind === 4) {
                values[key] = {type: 4, string: String(t.string)}
                entries[key] = Array.from(t.entries).map(v => String(v))
            } else if (kind === 0) { values[key] = {type: 0, value: Number(t.unnormalized)}; entries[key] = [] }
        }
        const identity = {}
        const player = Planck.getProperty("/Client/Preferences/Player")
        if (player && player.translator) identity.Player = player.translator.index
        for (const key of ["Name", "Product", "PlayerColor1A", "PlayerColor1B", "PlayerColor2A", "PlayerColor2B", "PlayerColor3A", "PlayerColor3B", "PlayerColor4A", "PlayerColor4B"]) {
            const p = Planck.getProperty("/Client/Preferences/Profile/Application/" + key)
            if (p && p.translator) identity[key] = key.indexOf("PlayerColor") === 0 ? String(p.translator.color) : String(p.translator.string)
        }
        return {native: values, entries: entries, identity: identity}
    }
    function scCopyPlaying() {
        for (const d of root.scDeckList()) {
            const p = Planck.getProperty("/Engine/Deck" + d + "/PlayState")
            if (!p || !p.translator) return true
            if (p.translator.state) return true
        }
        return false
    }
    function scCopyCurrentDrive() { return String(Planck.librarianController.devicesController.getCurrentDevicePath() || "") }
    function scCopySelect(label) {
        const bsc = Planck.librarianController.browserSourceControllerPtr()
        for (let i = 0; i < scCopySources.count; i++) {
            if (scCopySources.itemAt(i).label === label) {
                bsc.select(bsc.connectedSourceModel().index(i, 0)); return true
            }
        }
        return false
    }
    function scCopyBegin(peer) {
        scCopyPreviewAsked = false
        scCopyRequest("begin", {peer: peer}, function(ok, error) { if (!ok) scCopyNotice(error); else scCopyNotice(scT("Approve the request on the source deck")) })
    }
    function scCopySummary(value) {
        const skipped = (value.skippedNative || []).concat(value.skippedUI || [], value.skippedViews || [], value.skippedMidi || [])
        return scT("Stock preferences") + ": " + (value.native || []).length + "\n" +
               scT("EngineX settings") + ": " + (value.ui || []).length +
               (value.views ? "\n" + scT("Saved views") + ": " + value.views : "") +
               (value.midi ? "\n" + scT("MIDI mappings") + ": " + value.midi : "") +
               (value.noMidiMapper ? "\n" + scT("MIDI mappings") + ": " + scT("MIDI Controller Mapper is not installed") : "") +
               (skipped.length ? "\n" + scT("Skipped settings") + ": " + skipped.join(", ") : "")
    }
    function scCopyConfirm(preview, undo, failedImport) {
        if (scCopyPlaying()) { scCopyNotice(scT("Pause playback before copying or undoing settings")); return }
        const text = (preview ? scCopySummary(preview) + "\n\n" : "") +
                     scT("Engine will restart and playback will stop.") + "\n" +
                     scT("Player number, role, colours and identity stay on this deck.")
        scCopyOfferExtras(preview)
        const prompt = PlanckGUI.views.prompts.post({title: scT(undo ? "Undo last copy" : "Copy settings"), message: scCopyEscape(text), options: [{text: scT("Cancel"), role: Prompt.RejectRole}, {text: scT("OK"), role: Prompt.AcceptRole}]})
        if (scCopyViewsFound || scCopyMidiFound) prompt.extras = scCopyExtrasChecks
        prompt.finished.connect(function(role) {
            if (role !== Prompt.AcceptRole) {
                if (!undo) scCopyRequest("cancel", {}, function() {})
                return
            }
            if (scCopyPlaying()) { scCopyNotice(scT("Pause playback before copying or undoing settings")); return }
            const body = scCopyCapture()
            body.bundleHash = preview ? preview.bundleHash : ""
            body.confirmed = true; body.playing = false; body.previousDrive = scCopyCurrentDrive()
            body.includeViews = scCopyViews; body.includeMidi = scCopyMidi
            scCopyRequest(undo ? (failedImport ? "rollback" : "undo") : "apply", body, function(ok, error) {
                if (!ok) { scCopyRequest("cancel", {}, function() {}); scCopyNotice(error); return }
                if (scCopyPlaying()) {
                    scCopyRequest("cancel", {}, function() {})
                    scCopyNotice(scT("Pause playback before copying or undoing settings")); return
                }
                Planck.quit(QuitReasons.AnalyticsChange, true)
            })
        })
    }
    function scCopyUndo() { scCopyConfirm(null, true, !!scCopyState.rollback) }
    function scCopySourcePrompt(incoming) {
        scCopySeenIncoming = incoming.token
        const prompt = PlanckGUI.views.prompts.post({title: scT("Allow settings copy?"),
            message: scCopyEscape(scT("Allow this deck to read your preferences once?") + "\n" + incoming.peer), options: [{text: scT("No"), role: Prompt.RejectRole}, {text: scT("Yes"), role: Prompt.AcceptRole}]})
        prompt.finished.connect(function(role) {
            const body = role === Prompt.AcceptRole ? scCopyCapture() : {}
            body.token = incoming.token
            scCopyRequest(role === Prompt.AcceptRole ? "allow" : "deny", body, function(ok, error) { if (!ok) { scCopySeenIncoming = ""; scCopyNotice(error) } })
        })
    }
    function scCopyReceivePreview() {
        scCopyPreviewAsked = true
        scCopyRequest("preview", scCopyCapture(), function(preview, error) {
            if (!preview) { scCopyNotice(error); return }
            scCopyConfirm(preview, false, false)
        })
    }
    function scCopyFailure(message) {
        scCopyLoadStage = 0
        scCopySeenDone = scCopyNativeID
        const lp = Planck.getProperty("/Client/Preferences/Profile/LoadApplicationProfile")
        scCopyRequest("failed", {id: scCopyNativeID, loading: !!(lp && lp.translator && lp.translator.state)}, function(ok) {
            scCopyNotice(message)
            if (ok) scCopyConfirm(null, true, true)
        })
    }
    function scCopyLoadTick() {
        const op = scCopyState.operation || {}
        if (!scCopyLoadStage) return
        if (scCopyLoadStage <= 2 && Date.now() > scCopyLoadDeadline) { scCopyFailure(scT("Engine did not finish loading the profile")); return }
        const lp = Planck.getProperty("/Client/Preferences/Profile/LoadApplicationProfile")
        const load = lp ? lp.translator : null
        if (!load) return
        if (scCopyLoadStage === 1) {
            if (scCopyPlaying()) return
            if (scCopyCurrentDrive() !== scCopyState.drive) { scCopySelect("EngineX-Settings"); return }
            load.state = true
            scCopyLoadStarted = Date.now()
            scCopyLoadStage = 2
            return
        }
        if (scCopyLoadStage === 2) {
            if (load.state || Date.now() - scCopyLoadStarted < 500) return
            scCopyLoadStage = 3
            const capture = scCopyCapture(); capture.id = scCopyNativeID
            // A stick copy writes views.json while this Engine runs: hold the autosave, then read the views again.
            const views = op.operation === "usb" && scCopyViews
            if (views) root.scViewQuiet = Date.now() + 15000
            scCopyRequest("finish", capture, function(ok, error) {
                if (scCopyLoadStage !== 3) return
                if (!ok) { scCopyFailure(error); return }
                root.scCall()
                if (views) { scCopyViews = false; root.scViewReady = false; root.scViewsRead = false }
                scCopyReturning = op.operation !== "usb"
                scCopyReturnUntil = Date.now() + 3000
                if (scCopyReturning && op.previousDrive) scCopySelect(op.previousDrive.split("/").pop())
                scCopyLoadStage = 4
            })
            return
        }
        if (scCopyLoadStage === 4) {
            if (scCopyReturning) Planck.librarianController.devicesController.ejectDevice(scCopyState.drive)
            scCopyLoadStage = 0; scCopyUSBLoading = false
        }
    }
    function scCopyPanelOpen() {
        return !!(scControlCenterProp && scControlCenterProp.translator && scControlCenterProp.translator.state)
    }
    function scCopyHandleState(state) {
        if (!state) return
        if (state.incoming && state.incoming.token !== scCopySeenIncoming) scCopySourcePrompt(state.incoming)
        if (state.outgoing && !scCopyPeerBusy) {
            scCopyPeerBusy = true
            scCopyRequest("poll", {}, function(ok, error) { scCopyPeerBusy = false; if (!ok) scCopyNotice(error) })
        }
        if (state.received && !scCopyPreviewAsked) scCopyReceivePreview()
        const op = state.operation || {}
        if (scCopyLoadStage > 0 && op.phase !== "load" && op.phase !== "usb-load" && op.phase !== "done") scCopyLoadStage = 0
        if ((op.phase === "load" || (op.phase === "usb-load" && scCopyUSBLoading)) && scCopyNativeID !== op.id) {
            scCopyNativeID = op.id
            scCopyLoadDeadline = Date.now() + 15000
            scCopyLoadStarted = Date.now()
            scCopyLoadStage = op.phase === "usb-load" ? 2 : 1
        }
        if (op.phase === "done" && scCopyNativeID === op.id && scCopySeenDone !== op.id) {
            scCopySeenDone = op.id
            if (op.operation === "undo" || op.operation === "rollback") scCopyNotice(scT("Previous settings restored"))
            else scCopyNotice(scT("Settings copied"))
        }
        const lp = Planck.getProperty("/Client/Preferences/Profile/LoadApplicationProfile")
        if (op.phase === "failed" && op.operation === "usb" && scCopyClearedUSBID !== op.id && !(lp && lp.translator && lp.translator.state)) {
            scCopyUSBLoading = false
            scCopyClearedUSBID = op.id
            scCopyRequest("failed", {id: op.id, loading: false}, function(ok) { if (!ok) scCopyClearedUSBID = "" })
        }
        if (op.phase === "failed" && scCopySeenDone !== op.id) { scCopySeenDone = op.id; scCopyNotice(op.error) }
    }
    function scCopyPoll() {
        if (typeof root !== "undefined" && root && root.scPerformanceMode === "ultra" && !scCopyUSBLoading && scCopyLoadStage === 0) return
        const now = Date.now()
        if (scCopyRequests.length > 0) {
            let dirty = false
            for (const request of scCopyRequests) {
                if (!request.done && now - request.at > 12000) {
                    request.done = true; request.x.abort()
                    if (request.callback) request.callback(null, scT("Settings request timed out"))
                }
                if (request.done) dirty = true
            }
            if (dirty) scCopyRequests = scCopyRequests.filter(request => !request.done)
        }
        scCopyRequests = scCopyRequests.filter(request => !request.done)
        if (scCopyStatusBusy) return
        scCopyStatusBusy = true
        scCopyRequest("", {}, function(state, _err, raw) {
            scCopyStatusBusy = false
            if (!state) return
            const unchanged = typeof raw === "string" && raw !== "" && raw === scCopyLastRaw
            if (!unchanged) {
                scCopyLastRaw = typeof raw === "string" ? raw : ""
                scCopyState = state
            } else if (!state.outgoing && scCopyLoadStage === 0) {
                return
            }
            if (state.incoming && state.incoming.token !== scCopySeenIncoming) scCopySourcePrompt(state.incoming)
            if (state.outgoing && !scCopyPeerBusy) {
                scCopyPeerBusy = true
                scCopyRequest("poll", {}, function(ok, error) { scCopyPeerBusy = false; if (!ok) scCopyNotice(error) })
            }
            if (state.received && !scCopyPreviewAsked) scCopyReceivePreview()
            const op = state.operation || {}
            if (scCopyLoadStage > 0 && op.phase !== "load" && op.phase !== "usb-load" && op.phase !== "done") scCopyLoadStage = 0
            if ((op.phase === "load" || (op.phase === "usb-load" && scCopyUSBLoading)) && scCopyNativeID !== op.id) {
                scCopyNativeID = op.id
                scCopyLoadDeadline = Date.now() + 15000
                scCopyLoadStarted = Date.now()
                scCopyLoadStage = op.phase === "usb-load" ? 2 : 1
            }
            if (op.phase === "done" && scCopyNativeID === op.id && scCopySeenDone !== op.id) {
                scCopySeenDone = op.id
                const silentAutoUSB = op.operation === "usb" && scCopyAutoUSB
                scCopyAutoUSB = false
                if (op.operation === "undo" || op.operation === "rollback") scCopyNotice(scT("Previous settings restored"))
                else if (!silentAutoUSB) scCopyNotice(scT("Settings copied"))
            }
            if (op.phase === "failed" && op.operation === "usb" && scCopyClearedUSBID !== op.id && !Planck.getProperty("/Client/Preferences/Profile/LoadApplicationProfile").translator.state) {
                scCopyUSBLoading = false
                scCopyAutoUSB = false
                scCopyClearedUSBID = op.id
                scCopyRequest("failed", {id: op.id, loading: false}, function(ok) { if (!ok) scCopyClearedUSBID = "" })
            }
            if (op.phase === "failed" && scCopySeenDone !== op.id) { scCopyAutoUSB = false; scCopySeenDone = op.id; scCopyNotice(op.error) }
        })
        if (typeof root === "undefined" || !root || root.scPerformanceMode !== "ultra") scSharePoll()
    }
    function scShareRequest(body, done) {
        const x = new XMLHttpRequest()
        const request = {x: x, at: Date.now(), done: false, callback: done}
        scCopyRequests.push(request)
        x.onreadystatechange = function() {
            if (x.readyState !== 4 || request.done) return
            request.done = true
            let value = null
            try { value = JSON.parse(x.responseText) } catch (e) {}
            if (done) done(x.status === 200 ? value : null, value && value.error ? String(value.error) : scT("Settings request failed"), x.status, x.responseText)
        }
        x.open(body ? "POST" : "GET", "http://127.0.0.1:8080/v1/enginex/deck-share")
        if (body) {
            x.setRequestHeader("Content-Type", "application/json")
            x.send(JSON.stringify(body))
        } else x.send()
    }
    function scSharePoll() {
        const now = Date.now()
        if (!scSharePollXhr) {
            scSharePollXhr = new XMLHttpRequest()
            scSharePollXhr.onreadystatechange = function() {
                if (scSharePollXhr.readyState !== 4) return
                scShareStatusBusy = false
                if (scSharePollXhr.status !== 200) return
                const raw = scSharePollXhr.responseText || ""
                if (raw === scShareStateText) return
                let state = null
                try { state = JSON.parse(raw) } catch (e) {}
                if (!state) return
                scShareStateText = raw
                scShareState = state
            }
        }
        if (scSharePollXhr.readyState > 0 && scSharePollXhr.readyState < 4) {
            if (now - scSharePollAt > 12000) { scSharePollXhr.abort(); scShareStatusBusy = false }
            else return
        }
        if (scShareStatusBusy) return
        scShareStatusBusy = true
        scShareRequest(null, function(state, _err, _status, raw) {
            scShareStatusBusy = false
            if (!state) return
            if (typeof raw === "string" && raw !== "" && raw === scShareLastRaw) return
            scShareLastRaw = typeof raw === "string" ? raw : ""
            scShareState = state
        })
    }
    function scShareBegin(peer) {
        if (!scServerInput || root.isQuitting || scShareBusy) return
        scServerKind = "deckshare"
        scServerError = ""
        scServerDraft = {peer: String(peer || "")}
        scServerStep = 0
        scServerTyping = true
        const dlg = scServerInput.createObject(root)
        if (dlg && scServerDlgs.indexOf(dlg) < 0) scServerDlgs = scServerDlgs.concat([dlg])
    }
    function scShareSummaryText(sum) {
        if (!sum) return scT("Nothing copied")
        const lines = []
        if (sum.copied && sum.copied.length) lines.push(scT("Copied") + ": " + sum.copied.join(", "))
        if (sum.webdav && sum.webdav.length) lines.push("WebDAV: " + sum.webdav.join(", "))
        if (sum.nas && sum.nas.length) lines.push("NAS: " + sum.nas.join(", "))
        if (sum.skipped && sum.skipped.length) lines.push(scT("Skipped") + ": " + sum.skipped.join(", "))
        return lines.length ? lines.join("\n") : scT("Nothing copied")
    }
    function scShareSubmit(peer, code) {
        scShareBusy = true
        scShareRequest({action: "pull", peer: String(peer || ""), code: String(code || "")}, function(res, error) {
            scShareBusy = false
            if (!res) {
                PlanckGUI.views.prompts.post({title: scT("Copy logins failed"), message: scCopyEscape(scT(error)), options: [{text: scT("OK"), role: Prompt.AcceptRole}]})
                return
            }
            scShareStateText = ""
            scShareState = Object.assign({}, scShareState, {undo: !!res.undo, lastCopy: res.summary || null})
            scSharePoll()
            root.scCall("")
            // Logins and servers this deck already had are listed as skipped, not copied.
            const sum = res.summary || {}
            const copied = (sum.copied || []).length + (sum.webdav || []).length + (sum.nas || []).length
            PlanckGUI.views.prompts.post({title: scT(copied ? "Logins copied" : "Nothing copied"), message: scCopyEscape(scShareSummaryText(res.summary)), options: [{text: scT("OK"), role: Prompt.AcceptRole}]})
        })
    }
    function scShareUndo() {
        const sum = scShareState.lastCopy ? scShareSummaryText(scShareState.lastCopy) : ""
        const prompt = PlanckGUI.views.prompts.post({title: scT("Undo copied logins"), message: scCopyEscape(sum || scT("Undo copied logins")), options: [{text: scT("Cancel"), role: Prompt.RejectRole}, {text: scT("OK"), role: Prompt.AcceptRole}]})
        prompt.finished.connect(function(role) {
            if (role !== Prompt.AcceptRole) return
            scShareRequest({action: "undo"}, function(res, error) {
                if (!res) {
                    scShareStateText = ""
                    scSharePoll()
                    PlanckGUI.views.prompts.post({title: scT("Copy logins failed"), message: scCopyEscape(scT(error)), options: [{text: scT("OK"), role: Prompt.AcceptRole}]})
                    return
                }
                scShareStateText = ""
                scShareState = Object.assign({}, scShareState, {undo: !!res.undo, lastCopy: null})
                scSharePoll()
                root.scCall("")
                // kept: logins or servers that are no longer what the copy put there (another
                // account, a changed server) and were left as they are.
                const kept = res.kept && res.kept.length ? scT("Skipped") + ": " + res.kept.join(", ") : ""
                const done = res.restored || !kept ? scT("Previous logins restored") : ""
                PlanckGUI.views.prompts.post({title: scT("Undo copied logins"), message: scCopyEscape(done + (done && kept ? "\n" : "") + kept), options: [{text: scT("OK"), role: Prompt.AcceptRole}]})
            })
        })
    }
    Timer { interval: root.scCopyPollActive ? 1000 : 15000; repeat: true; running: root.scPerformanceMode !== "ultra" || root.scCopyUSBLoading || root.scCopyLoadStage > 0; onTriggered: root.scCopyPoll() }
    Timer { interval: 200; repeat: true; running: root.scCopyLoadStage > 0; onTriggered: root.scCopyLoadTick() }
    function scCopyUSBPrompt(dialog, show, finished, loadPreferences, extras) {
        const drive = scCopyCurrentDrive()
        const op = scCopyState.operation || {}
        const finish = function() { show.translator.state = false; finished.translator.state = true }
        if (op.phase === "load" || (scCopyReturning && Date.now() < scCopyReturnUntil && drive === op.previousDrive)) { finish(); return }
        const mode = typeof root !== "undefined" && root && ["ask", "always_yes", "always_no"].indexOf(String(root.scProfileLoadMode || "ask")) >= 0
            ? String(root.scProfileLoadMode) : "ask"
        if (mode === "always_no") { finish(); return }
        const body = scCopyCapture(); body.drive = drive
        scCopyRequest("usb-preview", body, function(preview, error) {
            // Engine raised this because a drive was selected, not because the user asked for a copy: say nothing.
            // The answer (and the DJ's Yes below) takes a moment, and Engine loads from the drive that is current then: with another
            // one selected or this one pulled, the question starts over for the drive that is there now.
            if (scCopyCurrentDrive() !== drive) { scCopyUSBPrompt(dialog, show, finished, loadPreferences, extras); return }
            if (!preview) { console.warn("settings-copy: drive profile preview failed: " + error); finish(); return }
            dialog.scCopyIncludeAvailable = !!preview.includeEngineXAvailable
            dialog.scCopyInclude = dialog.scCopyIncludeAvailable
            scCopyOfferExtras(preview)
            const apply = function(autoMode) {
                if (scCopyCurrentDrive() !== drive) { scCopyUSBPrompt(dialog, show, finished, loadPreferences, extras); return }
                const next = scCopyCapture()
                next.drive = drive; next.includeEngineX = autoMode ? false : dialog.scCopyInclude
                next.profileHash = preview.profileHash; next.confirmed = true
                next.includeViews = autoMode ? false : scCopyViews; next.includeMidi = autoMode ? false : scCopyMidi
                scCopyRequest("usb-prepare", next, function(ok, failure) {
                    if (!ok) { finish(); scCopyNotice(failure); return }
                    scCopyAutoUSB = !!autoMode
                    scCopyUSBLoading = true
                    loadPreferences()
                    finish()
                })
            }
            if (mode === "always_yes") { apply(true); return }
            const prompt = PlanckGUI.views.prompts.post({id: "LoadPreferencesDialog", title: dialog.messageText,
                message: scCopyEscape(scCopySummary(preview)), options: Prompt.No | Prompt.Yes})
            prompt.extras = extras
            prompt.finished.connect(function(role) {
                if (role !== Prompt.AcceptRole) { finish(); return }
                apply(false)
            })
        })
    }
    function scCopyExportDrive() {
        const drive = scCopySaveDrive
        scCopySaveDrive = ""
        if (!drive || drive === scCopyState.drive) return
        scCopyRequest("usb-export", {drive: drive}, function(ok, error) { if (!ok) scCopyNotice(error) })
    }
