import QtQuick 2.12
import QtQuick.Layouts 1.12
import EngineOS.UI.Style 1.0
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Base" as PrefsBase
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Entries/Base" as Entry

// Show: what Maestro plays, what comes next, and OSC on or off.
PrefsBase.FlickableTabContent {
    id: tab
    objectName: "maestroShowTab"
    property QtObject model

    readonly property var playing: model.playing
    readonly property var info: model.showInfo(playing ? playing.showId : model.status.sent)
    readonly property var energies: info && info.energy ? info.energy : []
    readonly property var requested: model.showInfo(model.status.sent)
    readonly property bool confirmed: !!playing && !!requested && requested.id === playing.showId

    content: [
        NativeSection {
            first: true
            label: "Maestro"
            Entry.SwitchEntry {
                objectName: "maestroOscSwitch"
                text: "Send shows to Maestro"
                enabled: tab.model.available && (!!tab.model.cfg.host || tab.model.oscRequested)
                checkedExternally: tab.model.oscRequested
                onClicked: tab.model.setOsc(!tab.model.oscRequested)
            }
            NativeHint {
                text: tab.model.status.error || (!tab.model.cfg.host ? "Set the Maestro address under Settings first." : "")
                warning: !!tab.model.status.error
            }
            Entry.PrefsValueEntry {
                text: "Address"
                value: tab.model.address
            }
        },
        NativeSection {
            label: tab.playing ? (tab.playing.status === "paused" ? "Paused on Maestro"
                : tab.playing.status === "stopped" ? "Stopped on Maestro" : "Playing on Maestro") : "Maestro playback"
            Entry.PrefsValueEntry {
                objectName: "maestroPlayingShow"
                text: "Show"
                value: tab.playing ? (tab.playing.show || tab.playing.showId)
                    : tab.model.showLabel(tab.model.status.sent) || (tab.model.linked ? "No active show" : "Maestro Auto")
            }
            Entry.PrefsValueEntry {
                text: "Cue"
                visible: !!tab.playing
                value: tab.playing ? tab.playing.index + (tab.playing.count ? " / " + tab.playing.count : "")
                    + (tab.playing.cue ? " · " + tab.playing.cue : "")
                    + (tab.playing.energy !== undefined ? " · Energy " + tab.playing.energy : "") : ""
            }
            NativeStripEntry {
                objectName: "maestroCueStrip"
                text: "Cues"
                visible: tab.energies.length > 0
                heights: tab.energies.map(function(e) { return 0.12 + 0.88 * e / 100 })
                current: tab.playing && tab.info && tab.playing.showId === tab.info.id ? tab.playing.index - 1 : -1
            }
            Entry.PrefsValueEntry {
                text: "Show type"
                visible: value.length > 0
                value: tab.model.summary(tab.playing ? tab.playing.showId : tab.model.status.sent)
            }
        },
        NativeSection {
            label: tab.model.follow ? "Deck follow" : "Next phrase"
            Entry.PrefsValueEntry {
                objectName: "maestroNextShow"
                text: tab.model.follow ? "Deck position" : "Next show"
                value: tab.model.follow
                    ? (tab.model.playingDeck ? tab.model.clock(Math.floor(tab.model.playingDeck.positionMs / 1000)) : "—")
                    : tab.model.showLabel(tab.model.status.next) || "No change queued"
            }
            Entry.PrefsValueEntry {
                text: "Deck"
                value: tab.model.playingDeck ? "Deck " + tab.model.playingDeck.deck
                    + (tab.model.playingDeck.title ? " · " + tab.model.playingDeck.title : "")
                    : "Waiting for a playing deck"
            }
            NativeStripEntry {
                objectName: "maestroPhraseStrip"
                text: tab.model.beatsLeft + (tab.model.beatsLeft === 1 ? " beat to go" : " beats to go")
                visible: !tab.model.follow && !!tab.model.status.valid
                heights: { var a = []; for (var i = 0; i < (tab.model.cfg.phrase || 32); i++) a.push(1); return a }
                litUntil: (tab.model.status.beat || 0) - 1
            }
            NativeHint {
                objectName: "maestroRequestState"
                warning: !!tab.model.status.planError || !!tab.model.follow && !tab.model.follow.confirmed
                    || tab.model.routeProblem(tab.model.status.next) !== ""
                text: tab.model.status.planError || (tab.model.follow ? tab.model.follow.message
                    || (tab.model.follow.requested ? "Cue " + tab.model.follow.index
                        + (tab.model.follow.confirmed ? " confirmed by Maestro" : " requested")
                        : "Waiting for deck position")
                    : tab.model.routeProblem(tab.model.status.next) || (tab.model.status.sent
                        ? (tab.confirmed ? "Confirmed by Maestro" : "Requested " + tab.model.showLabel(tab.model.status.sent))
                        : ""))
            }
        },
        Item { Layout.preferredHeight: 32 }
    ]
}
