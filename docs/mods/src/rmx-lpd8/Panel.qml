import QtQuick 2.12
import QtQuick.Controls 2.5
import QtQuick.Layouts 1.12

Rectangle {
    id: root
    width: 960
    height: 620
    color: "#080A0F"

    property string lang: "en"
    property string apiUrl: "http://127.0.0.1:17840"
    property bool settingsView: false
    property bool daemonOnline: false
    property bool enabled: true
    property bool midiConnected: false
    property string deviceName: ""
    property string clockSource: "local"
    property string lastEvent: "Ready"
    property string lastMidi: "--"
    property double bpm: 120.0
    property int dspRate: 44100
    property bool mainPlaying: false
    property int knobPreset: 0
    property int activeBank: 1
    property var samples: ["Kick", "Snare", "Clap", "Hi-Hat"]
    property var bandKnob: [0.5, 0.5, 0.5]
    property var knobCc: [-1, -1, -1, -1, -1, -1, -1, -1]
    property int sceneType: 0
    property double sceneKnob: 0.0
    property double subparamTime: 0.5
    property double subparamRes: 0.5
    property int xpadInstrument: 0
    property int xpadRollDiv: 0
    property bool sourceInput: true
    property bool sourceXPad: false
    property double samplerPitch: 1.0
    property double samplerLevel: 0.8
    property bool overdubOn: false
    property bool quantize: true
    property int overdubStep: 0
    property int overdubCount: 0
    property double inPeak: 0.0
    property double outPeak: 0.0
    property int learnKind: 0
    property int learnIdx: 0

    readonly property var sceneNames: ["FILTER", "ECHO BPM", "DUB ECHO", "SPIRAL", "PITCH ECHO", "SPACE", "SLIP ROLL", "FLANGER"]
    readonly property var instNames: ["KICK", "SNARE", "CLAP", "HI-HAT"]
    readonly property var rollNames: ["1/2", "1/4", "1/8", "1/16"]

    readonly property var trDict: ({
        en: {
            wait: "Waiting for Akai LPD8",
            consoleBtn: "◀ CONSOLE",
            settingsBtn: "⚙ SETTINGS",
            sceneTitle: "01 SCENE FX",
            isoTitle: "02 ISOLATOR (300Hz / 3kHz)",
            isoNote: "Pure LR4 Crossover + MIDI CONTROL (DSP DISABLED)",
            volTitle: "K8 X-PAD VOLUME",
            setHead: "SYSTEM SETTINGS · ENGINEX PIONEER FX, LPD8 PRESETS & MIDI LEARN",
            syncAudio: "Sync & Audio:",
            knobsLpd8: "LPD8 Knobs:",
            presetAuto: "Mixxx Auto (P1 CC0-7 / P2-4 CC1-8)",
            presetFixed: "Fixed CC 1-8",
            preset7k: "7 Knobs (K2-K8)",
            wavBanks: "WAV Banks:",
            learnOn: "MIDI LEARN ACTIVE: Move physical knob or pad on your Akai LPD8...",
            learnOff: "MIDI LEARN (tap a button then move physical control on LPD8):",
            webHint: "Full Studio WebUI (browser/tablet): http://<PLAYER-IP>:17840/   ·   DAC Rate: ",
            resetFactory: "Factory Reset MIDI",
            active: "● ACTIVE",
            toggle: "TOGGLE"
        },
        es: {
            wait: "Esperando Akai LPD8",
            consoleBtn: "◀ CONSOLA",
            settingsBtn: "⚙ AJUSTES",
            sceneTitle: "01 SCENE FX",
            isoTitle: "02 ISOLADOR (300Hz / 3kHz)",
            isoNote: "Crossover LR4 puro + EngineX Pioneer FX y Echo BPM",
            volTitle: "K8 VOLUMEN X-PAD",
            setHead: "AJUSTES DEL SISTEMA · LPD8 PRESETS Y MIDI LEARN (DSP DESACTIVADO)",
            syncAudio: "Sync y Audio:",
            knobsLpd8: "Perillas LPD8:",
            presetAuto: "Mixxx Auto (P1 CC0-7 / P2-4 CC1-8)",
            presetFixed: "CC 1-8 fijo",
            preset7k: "7 Knobs (K2-K8 sin K1)",
            wavBanks: "Bancos WAV:",
            learnOn: "MIDI LEARN ACTIVO: Mueve ahora el knob o pad físico en tu Akai LPD8...",
            learnOff: "MIDI LEARN DIRECTO (toca un botón y luego mueve el mando físico en el LPD8):",
            webHint: "Consola Web completa: http://<IP-PLAYER>:17840/   ·   Estado DAC: ",
            resetFactory: "Restaurar MIDI Fábrica",
            active: "● ACTIVO",
            toggle: "PULSAR"
        },
        zh: {
            wait: "等待连接 Akai LPD8",
            consoleBtn: "◀ 控制台",
            settingsBtn: "⚙ 设置",
            sceneTitle: "01 SCENE FX",
            isoTitle: "02 三段隔离器 (300Hz / 3kHz)",
            isoNote: "纯正 LR4 分频 + MIDI 控制（音频 DSP 已关闭）",
            volTitle: "K8 X-PAD 音量",
            setHead: "系统设置 · ENGINEX PIONEER FX、LPD8 预设与 MIDI 学习",
            syncAudio: "同步与音频:",
            knobsLpd8: "LPD8 旋钮:",
            presetAuto: "Mixxx 自动 (P1 CC0-7 / P2-4 CC1-8)",
            presetFixed: "固定 CC 1-8",
            preset7k: "7 旋钮 (K2-K8)",
            wavBanks: "WAV 采样库:",
            learnOn: "MIDI 学习开启：请转动 Akai LPD8 上的旋钮或按下打击垫...",
            learnOff: "直接 MIDI 学习（点击按钮后操作 LPD8 实体控制）：",
            webHint: "完整浏览器控制台: http://<设备IP>:17840/   ·   DAC 采样率: ",
            resetFactory: "恢复出厂 MIDI",
            active: "● 运行中",
            toggle: "切换"
        },
        tw: {
            wait: "等待連接 Akai LPD8",
            consoleBtn: "◀ 控制台",
            settingsBtn: "⚙ 設定",
            sceneTitle: "01 SCENE FX",
            isoTitle: "02 三段隔離器 (300Hz / 3kHz)",
            isoNote: "純正 LR4 分頻 + MIDI 控制（音訊 DSP 已關閉）",
            volTitle: "K8 X-PAD 音量",
            setHead: "系統設定 · ENGINEX PIONEER FX、LPD8 預設與 MIDI 學習",
            syncAudio: "同步與音訊:",
            knobsLpd8: "LPD8 旋鈕:",
            presetAuto: "Mixxx 自動 (P1 CC0-7 / P2-4 CC1-8)",
            presetFixed: "固定 CC 1-8",
            preset7k: "7 旋鈕 (K2-K8)",
            wavBanks: "WAV 取樣庫:",
            learnOn: "MIDI 學習開啟：請轉動 Akai LPD8 上的旋鈕或按下打擊墊...",
            learnOff: "直接 MIDI 學習（點擊按鈕後操作 LPD8 實體控制）：",
            webHint: "完整瀏覽器控制台: http://<裝置IP>:17840/   ·   DAC 取樣率: ",
            resetFactory: "恢復出廠 MIDI",
            active: "● 運行中",
            toggle: "切換"
        }
    })

    function tr(key) {
        var m = trDict[lang] || trDict.en
        return m[key] !== undefined ? m[key] : (trDict.en[key] || key)
    }

    function api(path, post) {
        var xhr = new XMLHttpRequest()
        xhr.open(post ? "POST" : "GET", apiUrl + path)
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            if (xhr.status !== 200) { daemonOnline = false; return }
            daemonOnline = true
            try {
                var v = JSON.parse(xhr.responseText)
                if (v.enabled !== undefined) enabled = !!v.enabled
                if (v.midiConnected !== undefined) midiConnected = !!v.midiConnected
                if (v.deviceName) deviceName = v.deviceName
                if (v.clockSource) clockSource = v.clockSource
                if (v.lastEvent) lastEvent = v.lastEvent
                if (v.lastMidi) lastMidi = v.lastMidi
                if (v.bpm !== undefined) bpm = v.bpm
                if (v.dspRate !== undefined && v.dspRate > 0) dspRate = v.dspRate
                if (v.mainPlaying !== undefined) mainPlaying = !!v.mainPlaying
                if (v.knobPreset !== undefined) knobPreset = v.knobPreset
                if (v.activeBank !== undefined) activeBank = v.activeBank
                if (v.samples) samples = v.samples
                if (v.bandKnob) bandKnob = v.bandKnob
                if (v.knobCc) knobCc = v.knobCc
                if (v.sceneType !== undefined) sceneType = v.sceneType
                if (v.sceneKnob !== undefined) sceneKnob = v.sceneKnob
                if (v.subparamTime !== undefined) subparamTime = v.subparamTime
                if (v.subparamRes !== undefined) subparamRes = v.subparamRes
                if (v.xpadInstrument !== undefined) xpadInstrument = v.xpadInstrument
                if (v.xpadRollDiv !== undefined) xpadRollDiv = v.xpadRollDiv
                if (v.sourceInput !== undefined) sourceInput = !!v.sourceInput
                if (v.sourceXPad !== undefined) sourceXPad = !!v.sourceXPad
                if (v.samplerPitch !== undefined) samplerPitch = v.samplerPitch
                if (v.samplerLevel !== undefined) samplerLevel = v.samplerLevel
                if (v.overdubOn !== undefined) overdubOn = !!v.overdubOn
                if (v.quantize !== undefined) quantize = !!v.quantize
                if (v.overdubStep !== undefined) overdubStep = v.overdubStep
                if (v.overdubCount !== undefined) overdubCount = v.overdubCount
                if (v.inPeak !== undefined) inPeak = v.inPeak
                if (v.outPeak !== undefined) outPeak = v.outPeak
                if (v.learnKind !== undefined) learnKind = v.learnKind
                if (v.learnIdx !== undefined) learnIdx = v.learnIdx
            } catch (e) {}
        }
        xhr.send()
    }

    Timer {
        interval: 120; running: true; repeat: true
        onTriggered: root.api("/api/state", false)
    }

    Component.onCompleted: root.api("/api/state", false)

    ColumnLayout {
        anchors.fill: parent
        anchors.margins: 10
        spacing: 8

        /* ---- Header Bar ---- */
        Rectangle {
            Layout.fillWidth: true
            height: 54
            radius: 8
            color: "#121722"
            border.color: "#252F42"

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: 12
                anchors.rightMargin: 10
                spacing: 8

                Rectangle {
                    width: 10; height: 10; radius: 5
                    color: daemonOnline && midiConnected ? "#2FE67B" : (daemonOnline ? "#FF9F1C" : "#FF4757")
                }

                ColumnLayout {
                    spacing: 0
                    Text {
                        text: "ENGINEX RMX STUDIO · AKAI LPD8"
                        color: "#EEF2F7"; font.bold: true; font.pixelSize: 13
                    }
                    Text {
                        text: (midiConnected ? (deviceName || "LPD8") : tr("wait")) + "  ·  " + dspRate + " Hz  ·  " + lastEvent
                        color: "#8292AD"; font.pixelSize: 10
                    }
                }

                Item { Layout.fillWidth: true }

                RowLayout {
                    spacing: 3
                    Repeater {
                        model: [
                            { k: "en", l: "EN" },
                            { k: "es", l: "ES" },
                            { k: "zh", l: "简" },
                            { k: "tw", l: "繁" }
                        ]
                        Button {
                            implicitWidth: 30; implicitHeight: 28
                            text: modelData.l
                            onClicked: root.lang = modelData.k
                            background: Rectangle { radius: 4; color: root.lang === modelData.k ? "#00E5FF" : "#1B2230" }
                            contentItem: Text { text: parent.text; color: root.lang === modelData.k ? "#080A0F" : "#8292AD"; font.bold: true; font.pixelSize: 10; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        }
                    }
                }

                Rectangle {
                    width: 118; height: 38; radius: 6; color: "#06080C"; border.color: mainPlaying ? "#2FE67B" : "#252F42"
                    ColumnLayout {
                        anchors.centerIn: parent; spacing: 0
                        Text { text: bpm.toFixed(1) + " BPM"; color: "#FFFFFF"; font.pixelSize: 13; font.bold: true; Layout.alignment: Qt.AlignHCenter }
                        Text { text: (mainPlaying ? "MAIN SYNC" : clockSource.toUpperCase()) + (quantize ? " · Q" : ""); color: "#00E5FF"; font.pixelSize: 9; Layout.alignment: Qt.AlignHCenter }
                    }
                }

                Button {
                    text: "TAP"
                    onClicked: root.api("/api/selector?pad=3&long=0", true)
                }

                Button {
                    text: settingsView ? tr("consoleBtn") : tr("settingsBtn")
                    onClicked: settingsView = !settingsView
                    background: Rectangle { radius: 6; color: settingsView ? "#00E5FF" : "#1B2230"; border.color: "#33415C" }
                    contentItem: Text { text: parent.text; color: settingsView ? "#080A0F" : "#FFFFFF"; font.bold: true; font.pixelSize: 11; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                }

                Button {
                    text: enabled ? "DSP ON" : "BYPASS"
                    onClicked: root.api("/api/control?enabled=" + (enabled ? 0 : 1), true)
                    background: Rectangle { radius: 6; color: enabled ? "#238636" : "#C82333" }
                    contentItem: Text { text: parent.text; color: "#FFFFFF"; font.bold: true; font.pixelSize: 11; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                }
            }
        }

        /* ---- View 1: Live RMX Studio Console ---- */
        RowLayout {
            visible: !settingsView
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: 8

            /* Bay 1: Scene FX */
            Rectangle {
                Layout.fillHeight: true
                Layout.preferredWidth: 300
                radius: 8; color: "#121722"; border.color: "#252F42"

                ColumnLayout {
                    anchors.fill: parent; anchors.margins: 10; spacing: 6

                    RowLayout {
                        Layout.fillWidth: true
                        Text { text: tr("sceneTitle"); color: "#FF9F1C"; font.bold: true; font.pixelSize: 11 }
                        Item { Layout.fillWidth: true }
                        Button {
                            text: "IN"
                            implicitHeight: 24
                            onClicked: root.api("/api/control?sourceInput=" + (sourceInput ? 0 : 1), true)
                            background: Rectangle { radius: 4; color: sourceInput ? "#00E5FF" : "#1B2230" }
                            contentItem: Text { text: parent.text; color: sourceInput ? "#080A0F" : "#EEF2F7"; font.bold: true; font.pixelSize: 10; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        }
                        Button {
                            text: "XPAD"
                            implicitHeight: 24
                            onClicked: root.api("/api/control?sourceXPad=" + (sourceXPad ? 0 : 1), true)
                            background: Rectangle { radius: 4; color: sourceXPad ? "#FF9F1C" : "#1B2230" }
                            contentItem: Text { text: parent.text; color: sourceXPad ? "#080A0F" : "#EEF2F7"; font.bold: true; font.pixelSize: 10; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        }
                    }

                    GridLayout {
                        Layout.fillWidth: true; columns: 2; rowSpacing: 5; columnSpacing: 5
                        Repeater {
                            model: 8
                            Button {
                                Layout.fillWidth: true; implicitHeight: 36
                                text: sceneNames[index]
                                onClicked: root.api("/api/control?sceneType=" + index, true)
                                background: Rectangle {
                                    radius: 5
                                    color: sceneType === index ? "#00E5FF" : "#1B2230"
                                    border.color: sceneType === index ? "#FFFFFF" : "#28344B"
                                }
                                contentItem: Text {
                                    text: parent.text; font.bold: true; font.pixelSize: 10
                                    color: sceneType === index ? "#080A0F" : "#EEF2F7"
                                    horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                                }
                            }
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true; height: 48; radius: 6; color: "#0B0E14"; border.color: "#252F42"
                        ColumnLayout {
                            anchors.fill: parent; anchors.margins: 6; spacing: 2
                            RowLayout {
                                Layout.fillWidth: true
                                Text { text: "K1 SCENE DIAL"; color: "#FF9F1C"; font.pixelSize: 10; font.bold: true }
                                Item { Layout.fillWidth: true }
                                Text { text: sceneKnob > 0.004 ? Math.round(sceneKnob * 100) + "%" : "OFF"; color: "#FFFFFF"; font.pixelSize: 11; font.bold: true }
                            }
                            Slider {
                                Layout.fillWidth: true; from: 0; to: 1; value: sceneKnob
                                onMoved: root.api("/api/control?scene=" + value.toFixed(3), true)
                            }
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true; spacing: 6
                        Text { text: "K2 TIME: " + Math.round(subparamTime * 100) + "%"; color: "#00E5FF"; font.pixelSize: 10; font.bold: true }
                        Item { Layout.fillWidth: true }
                        Text { text: "K3 FB: " + Math.round(subparamRes * 100) + "%"; color: "#00E5FF"; font.pixelSize: 10; font.bold: true }
                    }
                }
            }

            /* Bay 2: Clean 3-Band EQ Isolator */
            Rectangle {
                Layout.fillHeight: true
                Layout.preferredWidth: 270
                radius: 8; color: "#121722"; border.color: "#252F42"

                ColumnLayout {
                    anchors.fill: parent; anchors.margins: 10; spacing: 8

                    RowLayout {
                        Layout.fillWidth: true
                        Text { text: tr("isoTitle"); color: "#00E5FF"; font.bold: true; font.pixelSize: 11 }
                        Item { Layout.fillWidth: true }
                        Button { text: "FLAT"; implicitHeight: 24; onClicked: root.api("/api/control?band0=0.5&band1=0.5&band2=0.5", true) }
                    }

                    Repeater {
                        model: ["K5 LOW", "K6 MID", "K7 HIGH"]
                        Rectangle {
                            Layout.fillWidth: true; height: 58; radius: 6; color: "#0B0E14"; border.color: "#252F42"
                            ColumnLayout {
                                anchors.fill: parent; anchors.margins: 6; spacing: 2
                                RowLayout {
                                    Layout.fillWidth: true
                                    Text { text: modelData; color: "#8292AD"; font.pixelSize: 10; font.bold: true }
                                    Item { Layout.fillWidth: true }
                                    Text {
                                        readonly property int pct: Math.round((bandKnob[index] - 0.5) * 200)
                                        text: Math.abs(pct) <= 3 ? "FLAT" : ((pct > 0 ? "+" : "") + pct + "%")
                                        color: pct < -3 ? "#00E5FF" : (pct > 3 ? "#FF9F1C" : "#2FE67B")
                                        font.pixelSize: 10; font.bold: true
                                    }
                                }
                                Slider {
                                    Layout.fillWidth: true; from: 0; to: 1; value: bandKnob[index]
                                    onMoved: root.api("/api/control?band" + index + "=" + value.toFixed(3), true)
                                }
                            }
                        }
                    }

                    Item { Layout.fillHeight: true }

                    Text {
                        Layout.fillWidth: true
                        text: tr("isoNote")
                        color: "#7F8EA6"; font.pixelSize: 10; wrapMode: Text.WordWrap
                    }
                }
            }

            /* Bay 3: X-Pad Samples + Latched Rolls */
            Rectangle {
                Layout.fillHeight: true
                Layout.fillWidth: true
                radius: 8; color: "#121722"; border.color: "#252F42"

                ColumnLayout {
                    anchors.fill: parent; anchors.margins: 10; spacing: 8

                    RowLayout {
                        Layout.fillWidth: true
                        Text { text: "03 X-PAD · BANK " + activeBank; color: "#FF9F1C"; font.bold: true; font.pixelSize: 11 }
                        Item { Layout.fillWidth: true }
                        Button {
                            text: "■ STOP ROLL"
                            implicitHeight: 26
                            onClicked: root.api("/api/control?xpadRoll=0", true)
                            background: Rectangle { radius: 5; color: xpadRollDiv ? "#00E5FF" : "#1B2230" }
                            contentItem: Text { text: parent.text; color: xpadRollDiv ? "#080A0F" : "#EEF2F7"; font.bold: true; font.pixelSize: 10; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        }
                    }

                    /* Top 4 Pads: Sample Selector + One-shot */
                    GridLayout {
                        Layout.fillWidth: true; columns: 2; rowSpacing: 6; columnSpacing: 6
                        Repeater {
                            model: 4
                            Button {
                                Layout.fillWidth: true; height: 64
                                text: "PAD " + (index + 5) + "\n" + (samples[index] || instNames[index])
                                onClicked: root.api("/api/pad?fxpad=" + (index + 4) + "&vel=1&down=1", true)
                                background: Rectangle {
                                    radius: 7
                                    color: xpadInstrument === index ? "#3A2912" : "#1B2230"
                                    border.color: xpadInstrument === index ? "#FF9F1C" : "#33415C"
                                    border.width: xpadInstrument === index ? 2 : 1
                                }
                                contentItem: Text { text: parent.text; color: "#FFFFFF"; font.bold: true; font.pixelSize: 11; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                            }
                        }
                    }

                    /* Bottom 4 Pads: Latched Roll 1/2 .. 1/16 */
                    GridLayout {
                        Layout.fillWidth: true; columns: 2; rowSpacing: 6; columnSpacing: 6
                        Repeater {
                            model: 4
                            Button {
                                Layout.fillWidth: true; height: 64
                                readonly property bool isOn: xpadRollDiv === (index + 2)
                                text: "PAD " + (index + 1) + " · ROLL " + rollNames[index] + "\n" + (isOn ? tr("active") : tr("toggle"))
                                onClicked: root.api("/api/pad?fxpad=" + index + "&vel=1&down=1", true)
                                background: Rectangle {
                                    radius: 7
                                    color: isOn ? "#0C3B47" : "#1B2230"
                                    border.color: isOn ? "#00E5FF" : "#33415C"
                                    border.width: isOn ? 2 : 1
                                }
                                contentItem: Text { text: parent.text; color: "#FFFFFF"; font.bold: true; font.pixelSize: 11; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                            }
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true; height: 48; radius: 6; color: "#0B0E14"; border.color: "#252F42"
                        ColumnLayout {
                            anchors.fill: parent; anchors.margins: 6; spacing: 2
                            RowLayout {
                                Layout.fillWidth: true
                                Text { text: tr("volTitle"); color: "#FF9F1C"; font.pixelSize: 10; font.bold: true }
                                Item { Layout.fillWidth: true }
                                Text { text: Math.round(samplerLevel * 100) + "%"; color: "#FFFFFF"; font.pixelSize: 10; font.bold: true }
                            }
                            Slider {
                                Layout.fillWidth: true; from: 0; to: 1; value: samplerLevel
                                onMoved: root.api("/api/control?level=" + value.toFixed(3), true)
                            }
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true; spacing: 6
                        Button { Layout.fillWidth: true; text: overdubOn ? "OVERDUB ON (" + overdubCount + ")" : "OVERDUB OFF"; onClicked: root.api("/api/selector?pad=0&long=0", true) }
                        Button { text: "CLEAR"; onClicked: root.api("/api/selector?pad=0&long=1", true) }
                    }
                }
            }
        }

        /* ---- View 2: Integrated Prime 4 Touchscreen Settings & MIDI Calibration ---- */
        Rectangle {
            visible: settingsView
            Layout.fillWidth: true
            Layout.fillHeight: true
            radius: 8; color: "#121722"; border.color: "#33415C"

            ColumnLayout {
                anchors.fill: parent; anchors.margins: 14; spacing: 12

                Text { text: tr("setHead"); color: "#00E5FF"; font.bold: true; font.pixelSize: 13 }

                RowLayout {
                    Layout.fillWidth: true; spacing: 8
                    Text { text: tr("syncAudio"); color: "#8292AD"; font.pixelSize: 11; font.bold: true }
                    Button { text: quantize ? "Quantize: ON" : "Quantize: OFF"; onClicked: root.api("/api/control?quantize=" + (quantize ? 0 : 1), true) }
                    Button { text: sourceInput ? "FX IN: ON" : "FX IN: OFF"; onClicked: root.api("/api/control?sourceInput=" + (sourceInput ? 0 : 1), true) }
                    Button { text: sourceXPad ? "FX XPAD: ON" : "FX XPAD: OFF"; onClicked: root.api("/api/control?sourceXPad=" + (sourceXPad ? 0 : 1), true) }
                    Item { Layout.fillWidth: true }
                }

                RowLayout {
                    Layout.fillWidth: true; spacing: 8
                    Text { text: tr("knobsLpd8"); color: "#8292AD"; font.pixelSize: 11; font.bold: true }
                    Button { text: tr("presetAuto"); onClicked: root.api("/api/control?knobPreset=0", true) }
                    Button { text: tr("presetFixed"); onClicked: root.api("/api/control?knobPreset=1", true) }
                    Button { text: tr("preset7k"); onClicked: root.api("/api/control?knobPreset=2", true) }
                }

                RowLayout {
                    Layout.fillWidth: true; spacing: 8
                    Text { text: tr("wavBanks"); color: "#8292AD"; font.pixelSize: 11; font.bold: true }
                    Button { text: "Bank 1"; onClicked: root.api("/api/control?bank=0", true) }
                    Button { text: "Bank 2"; onClicked: root.api("/api/control?bank=1", true) }
                    Button { text: "Bank 3"; onClicked: root.api("/api/control?bank=2", true) }
                    Button { text: "Bank 4"; onClicked: root.api("/api/control?bank=3", true) }
                    Item { Layout.fillWidth: true }
                    Text { text: "Pitch: " + samplerPitch.toFixed(2) + "x"; color: "#EEF2F7"; font.pixelSize: 11 }
                    Button { text: "1.00x"; onClicked: root.api("/api/control?pitch=1", true) }
                }

                Text {
                    text: learnKind > 0 ? tr("learnOn") : tr("learnOff")
                    color: learnKind > 0 ? "#FF9F1C" : "#8292AD"
                    font.pixelSize: 11; font.bold: true
                }

                GridLayout {
                    Layout.fillWidth: true; columns: 4; rowSpacing: 6; columnSpacing: 8
                    Repeater {
                        model: 8
                        Button {
                            Layout.fillWidth: true
                            text: "Learn K" + (index + 1) + (knobCc[index] >= 0 ? " (CC " + knobCc[index] + ")" : " (Auto)")
                            onClicked: root.api("/api/learn?kind=knob&idx=" + index, true)
                        }
                    }
                    Repeater {
                        model: 8
                        Button {
                            Layout.fillWidth: true
                            text: "Learn PAD " + (index + 1)
                            onClicked: root.api("/api/learn?kind=pad&idx=" + index, true)
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    Text { text: tr("webHint") + dspRate + " Hz"; color: "#00E5FF"; font.pixelSize: 11 }
                    Item { Layout.fillWidth: true }
                    Button { text: tr("resetFactory"); onClicked: root.api("/api/learn?reset=1", true) }
                }
            }
        }
    }
}
