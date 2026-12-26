import QtQuick 2.12
import QtQuick.Controls 2.5
import QtQuick.Layouts 1.12

Rectangle {
    id: root
    width: 1024; height: 640; color: "#0f1722"
    property var state: ({})
    property string message: "Auto mode: plug DJM-450 rear USB-B (Mode 102) into either SC5000 USB-A, then enable."

    function effectiveRole() {
        if (!root.state) return "auto"
        var ar = root.state.activeRole || ""
        if (ar && ar !== "standby") return ar
        return root.state.role || "auto"
    }

    function isHosting() {
        var r = effectiveRole()
        return r === "left-host" || r === "right-host"
    }

    function isSending() {
        var r = effectiveRole()
        return r === "left-sender" || r === "right-sender"
    }

    function request(body) {
        var xhr = new XMLHttpRequest()
        xhr.open(body ? "POST" : "GET", "http://127.0.0.1:17844/" + (body ? "action" : "status"))
        if (body) xhr.setRequestHeader("Content-Type", "application/json")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            if (xhr.status !== 200) {
                root.message = xhr.responseText || "USB 4-Ch Mixer helper unavailable. Enable this Mod first."
                return
            }
            var val = JSON.parse(xhr.responseText)
            root.state = val
            var ar = (val.activeRole && val.activeRole !== "standby") ? val.activeRole : (val.role || "auto")
            if (val.error) {
                root.message = "NOTICE: " + val.error
            } else if (val.testTone && val.testTone !== "off") {
                root.message = "TEST TONE ACTIVE (" + val.testTone.toUpperCase() + " → " + (val.activeToneChannel || val.testTone).toUpperCase() + ") · 8ch 48 kHz S24_3LE"
            } else if (val.running && (ar === "left-host" || ar === "right-host")) {
                root.message = "LIVE (" + ar.toUpperCase() + ") · " + ((val.mixer && val.mixer.name) ? val.mixer.name : "DJM-450") + " · 8ch 48 kHz S24_3LE · Peer (" + (val.rightSource || "off") + ")"
            } else if (val.running && (ar === "left-sender" || ar === "right-sender")) {
                var sideLabel = (ar === "left-sender") ? "LEFT A+B" : "RIGHT A+B"
                root.message = "SENDING " + sideLabel + " (4ch 48 kHz S24_3LE) → " + ((val.rightInput && val.rightInput.peerAddr) ? val.rightInput.peerAddr : "discovering Host...")
            } else {
                root.message = "Standby (" + (val.deckSide || "left") + ") · DJM-450 Mode 102 (hold BEAT> + TAP + SEND/RETURN 1.5s) · Order: CH1 Left A · CH2 Right A · CH3 Left B (AUX) · CH4 Right B (MIC)"
            }
        }
        xhr.send(body ? JSON.stringify(body) : "")
    }

    function meterPeak(key) {
        if (!root.state || !root.state.meters || !root.state.meters[key]) return 0
        return Math.min(1.0, Math.max(0.0, root.state.meters[key].peak || 0))
    }

    function meterDb(key) {
        if (!root.state || !root.state.meters || !root.state.meters[key]) return "-inf"
        var d = root.state.meters[key].dbfs
        return (d <= -90) ? "-inf dB" : (d.toFixed(1) + " dB")
    }

    function quantizeState() {
        return (root.state && root.state.quantize) ? root.state.quantize : null
    }

    function quantizeBpmText() {
        var q = quantizeState()
        if (!q || !q.bpm || q.bpm <= 0) return "--.-- BPM"
        return Number(q.bpm).toFixed(2) + " BPM"
    }

    function quantizePhaseValue() {
        var q = quantizeState()
        if (!q || q.stale || q.source === "none") return 0
        return Math.min(0.9999, Math.max(0.0, Number(q.beatPhase || 0)))
    }

    function quantizeBadgeText() {
        var q = quantizeState()
        if (!q) return "DISARMED"
        if (q.enabled) return "ARMED"
        if (q.firmwareAutoDisarmed) return "AUTO-DISARMED (500ms)"
        if (q.stale) return "STALE"
        return "DISARMED"
    }

    Component.onCompleted: request(null)

    Timer {
        interval: (root.state && root.state.enabled) ? 250 : 2000
        running: root.visible
        repeat: true
        onTriggered: root.request(null)
    }

    ColumnLayout {
        anchors.fill: parent; anchors.margins: 16; spacing: 10

        // Header bar
        RowLayout {
            Layout.fillWidth: true; spacing: 10
            Label { text: "USB 4-CH MIXER · DJM-450"; color: "#ffffff"; font.pixelSize: 22; font.bold: true }
            Rectangle {
                radius: 4
                color: (root.state && root.state.running) ? "#114d36" : (root.state && root.state.error ? "#5e1922" : "#223042")
                Layout.preferredWidth: 168; Layout.preferredHeight: 28
                Label {
                    anchors.centerIn: parent
                    text: (root.state && root.state.running) ? "STREAMING · 48k/24b" : (root.state && root.state.enabled ? "WAITING DEVICE" : "STANDBY")
                    color: (root.state && root.state.running) ? "#54f0b1" : (root.state && root.state.error ? "#ff8b94" : "#b8cae0")
                    font.pixelSize: 12; font.bold: true
                }
            }
            Item { Layout.fillWidth: true }
            Button {
                text: (root.state && root.state.enabled) ? "STOP STREAM" : "START STREAM"
                highlighted: !!(root.state && root.state.enabled)
                onClicked: root.request({ action: (root.state && root.state.enabled) ? "disable" : "enable" })
            }
            Button {
                text: "Refresh USB"
                onClicked: root.request({ action: "refresh_devices" })
            }
        }

        // Status banner
        Rectangle {
            Layout.fillWidth: true; Layout.preferredHeight: 36; radius: 5
            color: (root.state && root.state.error) ? "#4a151d" : "#172434"
            Label {
                anchors.fill: parent; anchors.margins: 8
                verticalAlignment: Text.AlignVCenter
                text: root.message
                color: (root.state && root.state.error) ? "#ff9da5" : ((root.state && root.state.running) ? "#64f2b8" : "#dce7f5")
                font.pixelSize: 13; elide: Text.ElideRight
            }
        }

        // Role & Right-deck source controls
        RowLayout {
            Layout.fillWidth: true; spacing: 12

            Rectangle {
                Layout.fillWidth: true; Layout.preferredHeight: 92; radius: 6; color: "#15202e"; border.color: "#243447"
                ColumnLayout {
                    anchors.fill: parent; anchors.margins: 10; spacing: 6
                    Label {
                        text: "DECK ROLE" + ((root.state && root.state.deckSide) ? (" (THIS DECK: " + root.state.deckSide.toUpperCase() + " · ACTIVE: " + root.effectiveRole().toUpperCase() + ")") : "")
                        color: "#8ba3be"; font.pixelSize: 11; font.bold: true
                    }
                    RowLayout {
                        spacing: 6
                        Button {
                            text: "Auto (Plug Either)"
                            highlighted: !root.state || !root.state.role || root.state.role === "auto"
                            onClicked: root.request({ action: "set_role", role: "auto" })
                        }
                        Button {
                            text: "Left Host"
                            highlighted: !!(root.state && root.state.role === "left-host")
                            onClicked: root.request({ action: "set_role", role: "left-host" })
                        }
                        Button {
                            text: "Right Host"
                            highlighted: !!(root.state && root.state.role === "right-host")
                            onClicked: root.request({ action: "set_role", role: "right-host" })
                        }
                        Button {
                            text: "Peer Sender"
                            highlighted: !!(root.state && (root.state.role === "right-sender" || root.state.role === "left-sender"))
                            onClicked: {
                                var sr = (root.state && root.state.deckSide === "left") ? "left-sender" : "right-sender"
                                root.request({ action: "set_role", role: sr })
                            }
                        }
                    }
                }
            }

            Rectangle {
                Layout.fillWidth: true; Layout.preferredHeight: 92; radius: 6; color: "#15202e"; border.color: "#243447"
                visible: !root.isSending()
                ColumnLayout {
                    anchors.fill: parent; anchors.margins: 10; spacing: 6
                    Label {
                        text: (root.effectiveRole() === "right-host") ? "LEFT DECK SOURCE (CH1 + CH3)" : "PEER DECK SOURCE (CH2 + CH4 / CH1 + CH3)"
                        color: "#8ba3be"; font.pixelSize: 11; font.bold: true
                    }
                    RowLayout {
                        spacing: 8
                        Button {
                            text: "LAN Peer"
                            highlighted: !!(root.state && root.state.rightSource === "lan-peer")
                            onClicked: root.request({ action: "set_right_source", rightSource: "lan-peer" })
                        }
                        Button {
                            text: "USB Capture (0 LAN PCM)"
                            highlighted: !!(root.state && root.state.rightSource === "usb-capture")
                            onClicked: root.request({ action: "set_right_source", rightSource: "usb-capture" })
                        }
                        Button {
                            text: "Off (Single Deck)"
                            highlighted: !!(root.state && root.state.rightSource === "off")
                            onClicked: root.request({ action: "set_right_source", rightSource: "off" })
                        }
                    }
                }
            }

            Rectangle {
                Layout.fillWidth: true; Layout.preferredHeight: 92; radius: 6; color: "#15202e"; border.color: "#243447"
                visible: root.isSending()
                ColumnLayout {
                    anchors.fill: parent; anchors.margins: 10; spacing: 6
                    Label { text: "LINK TRANSPORT (ETHERNET <1ms vs WI-FI)"; color: "#8ba3be"; font.pixelSize: 11; font.bold: true }
                    RowLayout {
                        spacing: 8
                        Button {
                            text: "Auto (Wired First)"
                            highlighted: !root.state || !root.state.linkMode || root.state.linkMode === "auto"
                            onClicked: root.request({ action: "set_link_mode", linkMode: "auto" })
                        }
                        Button {
                            text: "Ethernet Only"
                            highlighted: !!(root.state && root.state.linkMode === "ethernet")
                            onClicked: root.request({ action: "set_link_mode", linkMode: "ethernet" })
                        }
                        Button {
                            text: "Wi-Fi Only"
                            highlighted: !!(root.state && root.state.linkMode === "wifi")
                            onClicked: root.request({ action: "set_link_mode", linkMode: "wifi" })
                        }
                    }
                }
            }
        }

        // Live 4-channel mapping meters
        Rectangle {
            Layout.fillWidth: true; Layout.preferredHeight: 146; radius: 6; color: "#15202e"; border.color: "#243447"
            ColumnLayout {
                anchors.fill: parent; anchors.margins: 10; spacing: 6
                Label {
                    text: "8-CHANNEL USB STREAM MAPPING (48 kHz · S24_3LE · Left A / Right A / Left B / Right B)"
                    color: "#8ba3be"; font.pixelSize: 11; font.bold: true
                }
                Repeater {
                    model: [
                        { key: "ch1LeftA",  name: "CH1 · Left A  (Slots 1-2 · 440 Hz)",  accent: "#38bdf8" },
                        { key: "ch2RightA", name: "CH2 · Right A (Slots 3-4 · 554 Hz)",  accent: "#a78bfa" },
                        { key: "ch3LeftB",  name: "CH3 · Left B  (Slots 5-6 · AUX · 659 Hz)", accent: "#34d399" },
                        { key: "ch4RightB", name: "CH4 · Right B (Slots 7-8 · MIC · 880 Hz)", accent: "#fbbf24" }
                    ]
                    delegate: RowLayout {
                        Layout.fillWidth: true; spacing: 10
                        Label { text: modelData.name; color: "#dce7f5"; font.pixelSize: 13; Layout.preferredWidth: 310 }
                        Rectangle {
                            Layout.fillWidth: true; Layout.preferredHeight: 18; radius: 4; color: "#0c131d"
                            Rectangle {
                                anchors.left: parent.left; anchors.top: parent.top; anchors.bottom: parent.bottom
                                width: parent.width * root.meterPeak(modelData.key)
                                radius: 4; color: modelData.accent
                            }
                        }
                        Label {
                            text: root.meterDb(modelData.key)
                            color: "#b8cae0"; font.pixelSize: 12; horizontalAlignment: Text.AlignRight
                            Layout.preferredWidth: 74
                        }
                    }
                }
            }
        }

        // Beat FX Quantize metadata status & explicit arm/disarm control (separate from test tones)
        Rectangle {
            Layout.fillWidth: true; Layout.preferredHeight: 74; radius: 6; color: "#15202e"; border.color: "#243447"
            RowLayout {
                anchors.fill: parent; anchors.margins: 10; spacing: 12
                ColumnLayout {
                    Layout.fillWidth: true; spacing: 4
                    RowLayout {
                        spacing: 8
                        Label { text: "BEAT FX QUANTIZE · EXQM v1 (DJM-450 USB MODE 102)"; color: "#8ba3be"; font.pixelSize: 11; font.bold: true }
                        Rectangle {
                            radius: 4; Layout.preferredHeight: 20; Layout.preferredWidth: 148
                            color: {
                                var q = root.quantizeState()
                                if (q && q.enabled) return "#114d36"
                                if (q && (q.firmwareAutoDisarmed || q.stale)) return "#5e1922"
                                return "#223042"
                            }
                            Label {
                                anchors.centerIn: parent
                                text: root.quantizeBadgeText()
                                color: {
                                    var q = root.quantizeState()
                                    if (q && q.enabled) return "#54f0b1"
                                    if (q && (q.firmwareAutoDisarmed || q.stale)) return "#ff9da5"
                                    return "#b8cae0"
                                }
                                font.pixelSize: 11; font.bold: true
                            }
                        }
                    }
                    RowLayout {
                        Layout.fillWidth: true; spacing: 12
                        Label {
                            text: "BPM: " + root.quantizeBpmText() +
                                  " · Phase: " + root.quantizePhaseValue().toFixed(2) +
                                  " · Beat #" + ((root.quantizeState() && root.quantizeState().beatIndex) ? root.quantizeState().beatIndex : 0) +
                                  " · Src: " + ((root.quantizeState() && root.quantizeState().source) ? root.quantizeState().source : "none") +
                                  " · Stale: " + ((root.quantizeState() && root.quantizeState().stale) ? "yes" : "no") +
                                  " · USB: " + ((root.quantizeState() && root.quantizeState().usbMode) ? "active" : "inactive")
                            color: "#dce7f5"; font.pixelSize: 12; elide: Text.ElideRight; Layout.fillWidth: true
                        }
                        Rectangle {
                            Layout.preferredWidth: 110; Layout.preferredHeight: 10; radius: 3; color: "#0c131d"
                            Rectangle {
                                anchors.left: parent.left; anchors.top: parent.top; anchors.bottom: parent.bottom
                                width: parent.width * root.quantizePhaseValue()
                                radius: 3; color: (root.quantizeState() && root.quantizeState().enabled) ? "#54f0b1" : "#38bdf8"
                            }
                        }
                    }
                }
                Button {
                    text: (root.quantizeState() && root.quantizeState().enabled) ? "DISARM QUANTIZE" : "ARM QUANTIZE"
                    highlighted: !!(root.quantizeState() && root.quantizeState().enabled)
                    onClicked: {
                        var armed = !!(root.quantizeState() && root.quantizeState().enabled)
                        root.request({ action: "set_quantize_enabled", enabled: !armed })
                    }
                }
            }
        }

        // 4-Tone channel mapping verification bar
        Rectangle {
            Layout.fillWidth: true; Layout.preferredHeight: 82; radius: 6; color: "#15202e"; border.color: "#243447"
            ColumnLayout {
                anchors.fill: parent; anchors.margins: 10; spacing: 6
                Label {
                    text: "4-TONE CHANNEL MAPPING VERIFICATION (-12 dBFS · 440 / 554 / 659 / 880 Hz)"
                    color: "#8ba3be"; font.pixelSize: 11; font.bold: true
                }
                RowLayout {
                    spacing: 8
                    Button {
                        text: "ALL 4 TONES"
                        highlighted: !!(root.state && root.state.testTone === "all")
                        onClicked: root.request({ action: "set_test_tone", mode: "all" })
                    }
                    Button {
                        text: "CYCLE 1→4"
                        highlighted: !!(root.state && root.state.testTone === "cycle")
                        onClicked: root.request({ action: "set_test_tone", mode: "cycle" })
                    }
                    Button {
                        text: "CH1 (440Hz)"
                        highlighted: !!(root.state && root.state.testTone === "ch1")
                        onClicked: root.request({ action: "set_test_tone", mode: "ch1" })
                    }
                    Button {
                        text: "CH2 (554Hz)"
                        highlighted: !!(root.state && root.state.testTone === "ch2")
                        onClicked: root.request({ action: "set_test_tone", mode: "ch2" })
                    }
                    Button {
                        text: "CH3 (659Hz)"
                        highlighted: !!(root.state && root.state.testTone === "ch3")
                        onClicked: root.request({ action: "set_test_tone", mode: "ch3" })
                    }
                    Button {
                        text: "CH4 (880Hz)"
                        highlighted: !!(root.state && root.state.testTone === "ch4")
                        onClicked: root.request({ action: "set_test_tone", mode: "ch4" })
                    }
                    Button {
                        text: "STOP TONES"
                        onClicked: root.request({ action: "set_test_tone", mode: "off" })
                    }
                }
            }
        }

        // Diagnostics footer
        Rectangle {
            Layout.fillWidth: true; Layout.fillHeight: true; radius: 6; color: "#121c29"; border.color: "#203042"
            GridLayout {
                anchors.fill: parent; anchors.margins: 10; columns: 2; columnSpacing: 16; rowSpacing: 4
                Label {
                    text: "USB Mixer: " + ((root.state && root.state.mixer && root.state.mixer.connected)
                        ? (root.state.mixer.name + " [" + root.state.mixer.usbId + "] · " + root.state.mixer.periodFrames + "/" + root.state.mixer.bufferFrames + "f · xruns=" + root.state.mixer.xruns)
                        : "Not connected (plug DJM-450 rear USB-B into either deck USB-A)")
                    color: "#b8cae0"; font.pixelSize: 12; elide: Text.ElideRight; Layout.fillWidth: true
                }
                Label {
                    text: "Engine 4ch Tap: " + ((root.state && root.state.tap4 && root.state.tap4.available)
                        ? (root.state.tap4.sampleRate + " Hz · " + root.state.tap4.activeChannels + "ch · alive=" + root.state.tap4.writerAlive)
                        : "Unavailable (4-Tone Test still works)")
                    color: "#b8cae0"; font.pixelSize: 12; elide: Text.ElideRight; Layout.fillWidth: true
                }
                Label {
                    text: "Peer Link: " + ((root.state && root.state.rightInput && root.state.rightInput.connected)
                        ? (((root.state.rightInput.transport || root.state.rightInput.mode) + " · ") + (root.state.rightInput.captureName || root.state.rightInput.peerAddr || "active") + " · " + (root.state.rightInput.latencyMs ? (root.state.rightInput.latencyMs + " ms · ") : "") + "buf=" + root.state.rightInput.bufferFrames + "/" + (root.state.rightInput.targetFrames || 288) + "f · drift=" + root.state.rightInput.driftPpm + " ppm")
                        : "Idle / waiting")
                    color: "#b8cae0"; font.pixelSize: 12; elide: Text.ElideRight; Layout.fillWidth: true
                }
                Label {
                    text: "Frames Out: " + ((root.state && root.state.mixer) ? root.state.mixer.framesWritten : 0) +
                          " · Peer Pkts: " + ((root.state && root.state.rightInput) ? (root.state.rightInput.packetsRx || root.state.rightInput.packetsTx || 0) : 0) +
                          " · Lost: " + ((root.state && root.state.rightInput) ? root.state.rightInput.seqLost : 0)
                    color: "#b8cae0"; font.pixelSize: 12; elide: Text.ElideRight; Layout.fillWidth: true
                }
            }
        }
    }
}
