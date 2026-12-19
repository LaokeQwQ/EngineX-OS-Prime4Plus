import airAssignments 1.0
import InputAssignment 0.1
import OutputAssignment 0.1
import QtQuick 2.12
import Planck 1.0

Item {
    id: module
    readonly property bool scPrime4SteadyLEDs: typeof assignment !== "undefined" && assignment !== null && assignment.objectName === "PRIME 4 Controller Assignment"

    readonly property bool isGlobal: typeof mixerChannelConfig === `undefined`
    readonly property string nameSuffix: channelNames.length === 1 ? `Mixer Channel ${channelNames[0]}` : ``

    objectName: `Sweep FX Select ${nameSuffix}`.trim()

    property var channelNames: []

    property var properties: []
    property var valueProperties: []

    // SweepFX Selection Buttons
    // `ListModel` MUST contain `ListElement`s with the following format:
    // ListElement {
    //  note: <button_midi_note>
    //  fxIndex: <index> from the enum in SweepEffectType.h
    // }
    property alias buttonsModel: sweepFxButtonsRepeater.model

    // When set to `true`, pressing on currently selected button won't have any effect.
    // Otherwise the effect will be set to Bypass.
    property bool alwaysOn: false

    property bool flashOnActive: false

    property int midiChannel: isGlobal ? globalConfig.midiChannel : mixerChannelConfig.midiChannel
    property int ledType: LedType.Simple
    property color idleLedColor: globalConfig.systemBlueLedColor
    property color selectedLedColor: globalConfig.systemWhiteLedColor

    enabled: isGlobal || mixerChannelConfig.inDJMode

    Repeater {
        id: sweepFxButtonsRepeater
        model: ListModel {}

        Item {
            ValueNoteAssignment {
                objectName: `Sweep Fx ${model.fxIndex} ${module.nameSuffix}`.trim()
                channel: module.midiChannel
                note: model.note
                enabled: module.enabled
                output: QtObject {
                    function setValue(channel, value, assignmentEnabled) {
                        if (!assignmentEnabled || !value) {
                            return
                        }

                        for (let i = 0; i < module.properties.length; ++i) {
                            let translator = module.properties[i].translator
                            let sweepFxType = model.fxIndex
                            if (!translator) {
                                return
                            }

                            if (!alwaysOn && translator.unnormalized === sweepFxType) {
                                sweepFxType = SweepEffect.Bypass
                            }

                            translator.unnormalized = sweepFxType
                        }
                    }
                }
            }

            OutputAssignment {
                id: sweepFxSelectLED
                objectName: `Sweep Fx LED ${model.fxIndex} ${module.nameSuffix}`.trim()
                properties: ({ ledValue: "" })

                readonly property bool assigned: module.properties[0].translator.unnormalized === model.fxIndex

                readonly property int ledValue: {
                    if (module.enabled) {
                        if (flashOnActive && !module.scPrime4SteadyLEDs) {
                            let active = false
                            for (let i = 0; i < module.valueProperties.length; ++i) {
                                let translator = module.valueProperties[i].translator

                                if (translator && Math.floor(translator.unnormalized) !== 0) {
                                    active = true
                                }
                            }
                            assigned && (globalConfig.flashState || !active) ? 127 : 1
                        } else {
                            assigned ? 127 : 1
                        }
                    } else {
                        0
                    }
                }

                function send() {
                    if (ledType === LedType.Simple) {
                        device.sendSimpleColor(module.midiChannel, model.note, ledValue)
                    } else if (ledType === LedType.RGB) {
                        if (ledValue === 127) {
                            device.sendColor(module.midiChannel, model.note, module.selectedLedColor)
                        } else if (ledValue > 0) {
                            device.sendColor(module.midiChannel, model.note, Qt.darker(module.idleLedColor))
                        } else {
                            device.sendColor(module.midiChannel, model.note, globalConfig.padOffColor)
                        }
                    }
                }

                Component.onCompleted: send()

                // This is here to ensure the LEDs light up after the device has switched to internal mixer mode, since
                // they sometimes get turned off by the hardware. We hope that one day this will be fixed in hardware.
                Timer {
                    interval: 3000
                    running: true
                    repeat: false
                    onTriggered: {
                        sweepFxSelectLED.send()
                    }
                }
            }
        }
    }

    Component.onCompleted: {
        let propTmp = []
        let valuePropTmp = []
        for (let i = 0; i < channelNames.length; ++i) {
            let sweepFxTypePath = `/Engine/Mixer/Channel${channelNames[i]}/SweepFx/Type`
            propTmp[i] = Planck.getProperty(sweepFxTypePath)

            let sweepFxValuePath = `/Engine/Mixer/Channel${channelNames[i]}/SweepFx/Value`
            valuePropTmp[i] = Planck.getProperty(sweepFxValuePath)
        }

        module.properties = propTmp
        module.valueProperties = valuePropTmp
    }
}
