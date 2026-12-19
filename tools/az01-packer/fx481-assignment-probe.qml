// Sandbox-only #481 observation. The root UI still supplies the real Engine
// /Engine/Mixer/Channel1/DJFx/Active translator; this probe instantiates the
// patched controller-side DJFxActivate with a recording device and drives the
// shared /GUI/Scripted/EngineXFxLedReplay bridge. It is never shipped.
import QtQuick 2.12
import Planck 1.0
import ControlSurfaceModules 0.1

Item {
    id: probe
    visible: false

    readonly property var activeProp: Planck.getProperty("/Engine/Mixer/Channel1/DJFx/Active")
    readonly property var replayRef: Planck.createProperty("EngineXFxLedReplay", false, 3)
    readonly property var replayProp: replayRef && Planck.getProperty("/GUI/Scripted/EngineXFxLedReplay")
    property var ledValues: []
    property int phase: 0
    property int loads: 0
    property bool failed: false
    property int expectedValue: -1
    property int waitTicks: 0

    QtObject {
        id: device
        function sendSimpleColor(channel, note, value) {
            probe.ledValues = probe.ledValues.concat([Number(value)])
            console.warn("FX481ASSIGN LED|channel=" + channel + "|note=" + note + "|value=" + value + "|")
        }
    }

    QtObject {
        id: globalConfigObject
        property bool shift: false
        property bool flashStateFast: false
        property bool outOfBoxUpdateScreenShowing: false
        property int activePlaylistDeckIndex: -1
        property int bluetoothDeckNumber: -1
    }

    // Explicit context property for the imported assignment component.
    property var globalConfig: globalConfigObject

    QtObject {
        id: channel1
        readonly property string nameSuffix: "Channel1"
        readonly property string djfxPath: "/Engine/Mixer/Channel1/DJFx/"
        readonly property bool inDJMode: true
        readonly property bool active: !!(probe.activeProp && probe.activeProp.translator && probe.activeProp.translator.state)
    }

    QtObject {
        id: fxConfig
        property int midiChannel: 0
        property bool hasSendStyleEffects: false
        property bool hasFxDisplays: false
        property bool fxEnabled: true
        property var channelNames: ["Channel1"]
        property var channel: ({"Channel1": channel1})
    }

    ListModel {
        id: activateControlsModel
        ListElement { note: 40; midiChannel: 0 }
    }

    DJFxActivate {
        id: assignment
        fxActivateType: 0 // FxActivateType.Button
        activateControlsModel: activateControlsModel
    }

    function pulseReplay() {
        const p = probe.replayProp && probe.replayProp.translator
            ? probe.replayProp : Planck.getProperty("/GUI/Scripted/EngineXFxLedReplay")
        if (!p || !p.translator) return false
        p.translator.state = false
        p.translator.state = true
        return true
    }

    function check(value, label) {
        console.warn("FX481ASSIGN " + label + "|" + (value ? "PASS" : "FAIL") + "|")
        if (!value) failed = true
    }

    function request(active, label) {
        probe.activeProp.translator.state = active
        probe.check(probe.pulseReplay(), label)
        probe.expectedValue = active ? 127 : 1
        probe.waitTicks = 0
    }

    function observed(label) {
        const last = probe.ledValues.length ? probe.ledValues[probe.ledValues.length - 1] : -1
        if (last === probe.expectedValue) {
            probe.check(true, label)
            return true
        }
        if (++probe.waitTicks > 10) {
            probe.check(false, label + "-timeout-last=" + last + "-expected=" + probe.expectedValue)
            return true
        }
        return false
    }

    Timer {
        interval: 300
        repeat: true
        running: true
        onTriggered: {
            if (!probe.activeProp || !probe.replayProp || !probe.replayProp.translator) return
            if (probe.phase === 0) {
                probe.ledValues = []
                probe.request(true, "bridge-on-requested")
                probe.phase = 1
                return
            }
            if (probe.phase === 1) {
                if (!probe.observed("engine-active-to-stock-led-on")) return
                probe.request(false, "bridge-off-requested")
                probe.phase = 2
                return
            }
            if (probe.phase === 2) {
                if (!probe.observed("engine-inactive-to-stock-led-dim")) return
                probe.loads = 0
                probe.request(true, "load-bridge-requested-0")
                probe.phase = 3
                return
            }
            if (probe.phase === 3) {
                if (!probe.observed("load-" + probe.loads + "-stock-led")) return
                probe.loads++
                if (probe.loads < 30) {
                    probe.request((probe.loads % 2) === 0, "load-bridge-requested-" + probe.loads)
                    return
                }
                probe.check(!probe.failed, "real-engine-assignment-replay")
                console.warn("FX481ASSIGN DONE|" + (probe.failed ? "FAIL" : "PASS") + "|JP21-pack|loads=" + probe.loads + "|events=" + probe.ledValues.length + "|")
                Planck.getProperty("/Client/Quit").translator.state = true
                stop()
            }
        }
    }
}
