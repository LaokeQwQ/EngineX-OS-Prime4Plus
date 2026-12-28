import airAssignments 1.0
import InputAssignment 0.1
import OutputAssignment 0.1
import QtQuick 2.12

Item {
    id: module
    readonly property bool scPrime4SteadyLEDs: typeof assignment !== "undefined" && assignment !== null && assignment.objectName === "PRIME 4 Controller Assignment"
    objectName: "Play/Cue Module %1".arg(deckConfig.name).trim()

    property int cueNote
    property int playNote
    property int cueShiftAction: Action.None
    property int playLedType: LedType.None

    readonly property string cueShiftString: util.actionToString(cueShiftAction)

    ValueNoteAssignment {
        objectName: "Cue %1".arg(deckConfig.name).trim()
        channel: deckConfig.midiChannel
        note: module.cueNote

        enabled: deckConfig.inDJMode
        output: ActionOutput {
            target: PropertyTarget {
                path: deckConfig.activeDeckTrackPath + (globalConfig.shift ? cueShiftString : "CueAction")
            }
        }
    }

    OutputAssignment {
        objectName: "Cue LED %1".arg(deckConfig.name).trim()
        properties: ({ ledValue: "" })

        readonly property int ledValue: {
            if (deckConfig.inDJMode) {
                if (deckConfig.cueLEDState) {
                    127
                } else if (deckConfig.cueLEDFlashing) {
                    deckConfig.tempoSyncedFlashState ? 127 : 0
                } else {
                    1
                }
            } else {
                0
            }
        }

        function send() {
            device.sendSimpleColor(deckConfig.midiChannel, module.cueNote, ledValue)
        }

        Component.onCompleted: send()
    }

    ValueNoteAssignment {
        id: play
        objectName: "Play Deck%1".arg(deckConfig.name)
        note: module.playNote
        channel: deckConfig.midiChannel
        enabled: !globalConfig.shift && !deckConfig.inLineInMode
        readonly property string rootPath: deckConfig.inPlaylistDeckMode
            ? globalConfig.playlistDeckPath
            : deckConfig.inBluetoothMode
              ? globalConfig.bluetooth.path
              : deckConfig.activeDeckPath

        output: ActionOutput {
            target: PropertyTarget {
                path: play.rootPath + "Play"
            }
        }
    }

    ValueNoteAssignment {
        objectName: "Play Stutter Deck%1".arg(deckConfig.name)
        note: module.playNote
        channel: deckConfig.midiChannel
        enabled: globalConfig.shift && deckConfig.inDJMode
        output: ActionOutput {
            target: PropertyTarget {
                path: deckConfig.activeDeckTrackPath + "PlayStutter"
            }
        }
    }

    Loader {
        active: module.playLedType === LedType.Simple

        sourceComponent: OutputAssignment {
            objectName: "Play LED Deck%1".arg(deckConfig.name)
            enabled: !deckConfig.inComputerMode
            properties: ({ ledValue: "", enabled: "" })

            readonly property int ledValue: {
                if (module.scPrime4SteadyLEDs) {
                    if (deckConfig.inLineInMode) return 0
                    if (deckConfig.inBluetoothMode) return globalConfig.bluetooth.play ? 127 : 0
                    return ((deckConfig.songLoaded && deckConfig.playing) || deckConfig.playlistDeckPlaying) ? 127 : 0
                }

                if (deckConfig.inLineInMode) {
                    return 0
                }

                if (deckConfig.inBluetoothMode) {
                    return globalConfig.bluetooth.play ? 127 : 1
                }

                if (deckConfig.downloading) {
                    deckConfig.playAfterDownload ? 127 : 0
                } else if (deckConfig.playing || deckConfig.playlistDeckPlaying) {
                    127
                } else if (deckConfig.songLoaded && (deckConfig.cueLEDState || !deckConfig.cueLEDFlashing)) {
                    deckConfig.tempoSyncedFlashState ? 127 : 0
                } else {
                    1
                }
            }

            function send() {
                if (enabled) {
                    device.sendSimpleColor(deckConfig.midiChannel, module.playNote, ledValue)
                }
            }
            Component.onCompleted: send()
        }
    }

    Loader {
        active: module.playLedType === LedType.RGB

        sourceComponent: ColorOutputAssignment {
            objectName: `RGB Play LED Deck ${deckConfig.name}`
            channel: deckConfig.midiChannel
            idx: module.playNote

            onColor: {
                if (deckConfig.inLineInMode) {
                    return "black"
                }

                if (deckConfig.inBluetoothMode) {
                    return globalConfig.bluetooth.play
                        ? Qt.lighter(deckConfig.activeDeckColor, 1.1)
                        : Qt.darker(deckConfig.activeDeckColor, 2.1)
                }

                if (deckConfig.downloading) {
                    deckConfig.playAfterDownload ? Qt.lighter(deckConfig.activeDeckColor, 1.1) : offColor
                } else if (deckConfig.playing || deckConfig.playlistDeckPlaying) {
                    Qt.lighter(deckConfig.activeDeckColor, 1.1)
                } else if (deckConfig.songLoaded && (deckConfig.cueLEDState || !deckConfig.cueLEDFlashing)) {
                    deckConfig.tempoSyncedFlashState ? Qt.lighter(deckConfig.activeDeckColor, 1.1) : offColor
                } else {
                    Qt.darker(deckConfig.activeDeckColor, 2.1)
                }
            }
        }
    }
}
