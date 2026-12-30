// Only in the gate's copy of QmlWarnings.qml. Read About and drive the same
// Playlist Bank, library, Stems queue and transport that the panel uses.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property bool leaving: "@PHASE@" === "leave"
    readonly property string bank: "/Client/Librarian/PlaylistBank/"
    readonly property string deck: "/Engine/Deck1/"
    property int step: 0
    property int ticks: 0

    Repeater {
        id: sources
        model: Planck.librarianController ? Planck.librarianController.browserSourceControllerPtr().connectedSourceModel() : null
        delegate: Item { property string label: String(model.name || "") }
    }
    function selectCard() {
        const b = Planck.librarianController.browserSourceControllerPtr()
        for (let i = 0; i < sources.count; ++i) {
            if (sources.itemAt(i).label.indexOf("SET") < 0) continue
            b.select(b.connectedSourceModel().index(i, 0))
            return true
        }
        return false
    }
    function get(path) { return Planck.getProperty(path).translator }
    function about(o, seen) {
        if (!o || seen.has(o)) return ""
        seen.add(o)
        if (o.objectName === "Version") return String(o.text).replace(/<[^>]*>/g, "").split(" (github.com")[0]
        for (const c of Array.from(o.children || []).concat([o.contentItem, o.item])) {
            const version = about(c, seen)
            if (version) return version
        }
        return ""
    }
    function render() {
        const lc = Planck.librarianController
        for (let i = 0; i < 32; ++i) {
            const id = i * 281474976710656 + @TRACK@
            const url = String(lc.collectionController.getTrackUrisFromUniversalIds([id]) || "")
            if (url.indexOf("/gate-451/") < 0) continue
            console.warn("WAY render|" + id + "|")
            lc.stemsQueueManager.startRenderTracks(String(id))
            return
        }
        console.warn("WAY error|no library slot for kept track|")
    }

    Timer {
        interval: 1000
        repeat: true
        running: true
        onTriggered: {
            try {
                ++probe.ticks
                switch (probe.step) {
                case 0:
                    if (!PlanckGUI.views.splashScreenController.viewModel.isUnlocked) return
                    PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameSettings)
                    break
                case 1:
                    if (probe.ticks < 4) return
                    console.warn("WAY About|" + about(probe.Window.window.contentItem, new Set()) + "|")
                    // SYSTEM ONE waits for the physical platter while its motor is on.
                    if ("@BOARD@" === "RMZ2") {
                        for (const d of [1, 2]) get("/Engine/Deck" + d + "/ExternalPlatterMotorOn").state = false
                        console.warn("WAY motor|" + get(deck + "ExternalPlatterMotorOn").state + "|")
                    }
                    get("/GUI/CloseDialogs").state = true
                    get("/GUI/ShowBrowseView").state = true
                    break
                case 2:
                    if (!selectCard() && probe.ticks < 15) return
                    break
                case 3:
                    get("/Client/Librarian/Collections").string = "Craylist"
                    if (leaving) {
                        const lc = Planck.librarianController
                        lc.craylistController.select(lc.devicesController.selectedDeviceCraylistRootModelIndex, 1, true, false)
                    }
                    break
                case 4:
                    if (probe.ticks < 3) return
                    get(bank + (leaving ? "StoreA" : "RecallA")).trigger()
                    break
                case 5:
                    const cc = Planck.librarianController.currentCollectionController
                    const rows = cc && cc.collectionModel ? cc.collectionModel.rowCount() : -1
                    if ((!get(bank + "LoadedA").state || rows !== 8) && probe.ticks < 12) return
                    console.warn("WAY A|" + get(bank + "LoadedA").state + "|" + get("/Client/Librarian/Collections").string + "|" + rows + "|")
                    if (leaving) render()
                    break
                case 6:
                    if (leaving && (probe.ticks < 6 || Planck.librarianController.stemsQueueManager.renderStemsQueueCount > 0) && probe.ticks < 60) return
                    get("/Client/Librarian/AddToDatabaseAndLoadToDeck1").url = "file:///data/enginex/Stream/Stems/gate-451/Gate%20Artist%20-%20Gate%20Import.wav"
                    break
                case 7:
                    if (!get(deck + "Track/SongLoaded").state && probe.ticks < 30) return
                    console.warn("WAY load|" + get(deck + "Track/SongLoaded").state + "|" + (get(deck + "Track/TrackNetworkPath").string || get(deck + "Track/SongName").string) + "|")
                    interval = 200
                    get(deck + "Play").state = true
                    break
                case 8:
                    console.warn("WAY play|" + get(deck + "PlayState").state + "|" + get(deck + "Track/TrackPosition").unnormalized + "|")
                    if (probe.ticks < 15) return
                    interval = 1000
                    get(deck + "Play").state = false
                    break
                case 9:
                    console.warn("WAY done|")
                    break
                case 10:
                    if (probe.ticks < 6) return
                    running = false
                    Qt.callLater(() => Planck.quit(QuitReasons.Poweroff, true))
                    break
                }
                ++probe.step
                probe.ticks = 0
            } catch (e) {
                console.warn("WAY error|" + probe.step + "|" + e + "|")
                console.warn("WAY done|")
                running = false
            }
        }
    }
}
