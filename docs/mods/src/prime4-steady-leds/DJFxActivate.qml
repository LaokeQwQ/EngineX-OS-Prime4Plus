import airAssignments 1.0
import InputAssignment 0.1
import OutputAssignment 0.1
import QtQuick 2.12

import "private"

Item {
    id: module
    readonly property bool scPrime4SteadyLEDs: typeof assignment !== "undefined" && assignment !== null && assignment.objectName === "PRIME 4 Controller Assignment"

    property int fxActivateType

    // * If `DJFxActivate` is in the Global scope:
    // ListElement {
    //     midiChannel [int]
    //     note [int]
    // }
    // * If `DJFxActivate` is inside a `Repeater`:
    // ListElement {
    //     note [int]
    // }
    property ListModel activateControlsModel

    property bool flashOnActive: false
    property bool hasLeds: module.fxActivateType === FxActivateType.Button

    // When `true`, there's one button that de/activates DJFX on all decks (i.e. on JP11)
    readonly property bool isGlobal: fxConfig.channelNames.length !== activateControlsModel.count

    Repeater {
        model: fxConfig.channelNames

        FxActivate {
            objectName: "FX Activate %1".arg(fxConfig.channel[modelData].nameSuffix).trim()
            enabled: (module.fxActivateType !== FxActivateType.Button || !globalConfig.shift) &&
                (module.isGlobal || fxConfig.channel[modelData].inDJMode)

            targetPath: fxConfig.channel[modelData].djfxPath + "Active"
        }
    }

    Loader {
        active: module.fxActivateType === FxActivateType.Button
        sourceComponent: Repeater {
            model: module.activateControlsModel

            Item {
                id: fxExtrasItem

                readonly property string nameSuffix: model.count > 1 ? fxConfig.channelNames[model.index] : ""
                readonly property int midiChannel: !!model.midiChannel ? model.midiChannel : fxConfig.midiChannel

                // Checking only the 1st channel is sufficient, as in the
                // 'global' case, all channels match and in the 'per channel'
                // case, we just check that side's (only) channel.
                readonly property var mixerChannel: fxConfig.channel[fxConfig.channelNames[0]]
                readonly property bool inDJMode: module.isGlobal || mixerChannel.inDJMode

                ValueNoteAssignment {
                    objectName: "FX Enable Toggle %1".arg(nameSuffix).trim()
                    enabled: !fxConfig.hasFxDisplays && fxExtrasItem.inDJMode && globalConfig.shift
                    channel: fxExtrasItem.midiChannel
                    note: model.note
                    output: ActionOutput {
                        target: PropertyTarget {
                            path: "/GUI/FxViewEnabled"
                        }
                    }
                }
            }
        }
    }

    Loader {
        active: module.hasLeds
        sourceComponent: Repeater {
            model: module.activateControlsModel

            Item {
                id: fxLEDsItem

                readonly property string nameSuffix: model.count > 1 ? fxConfig.channelNames[model.index] : ""
                readonly property int midiChannel: !!model.midiChannel ? model.midiChannel : fxConfig.midiChannel

                // Checking only the 1st channel is sufficient, as in the
                // 'global' case, all channels match and in the 'per channel'
                // case, we just check that side's (only) channel.
                readonly property var mixerChannel: isGlobal
                    ? fxConfig.channel[fxConfig.channelNames[0]]
                    : fxConfig.channel[fxConfig.channelNames[model.index]]
                readonly property bool inDJMode: module.isGlobal || mixerChannel.inDJMode

                OutputAssignment {
                    objectName: "FX Enable LED %1".arg(nameSuffix).trim()
                    properties: ({ ledValue: "" })

                    readonly property bool fxOn: fxLEDsItem.mixerChannel.active

                    readonly property int ledValue: {
                        if (fxLEDsItem.inDJMode && fxConfig.fxEnabled) {
                            if (fxOn && (module.scPrime4SteadyLEDs || !module.flashOnActive || globalConfig.flashStateFast)) {
                                127
                            } else {
                                1
                            }
                        } else {
                            0
                        }
                    }

                    function send() {
                        device.sendSimpleColor(fxLEDsItem.midiChannel, model.note, ledValue)
                    }

                    Component.onCompleted: send()
                }
            }
        }
    }
}
