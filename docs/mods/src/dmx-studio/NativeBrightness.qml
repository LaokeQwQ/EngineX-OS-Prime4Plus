import QtQuick 2.12
import QtQuick.Controls 2.12
import QtQuick.Layouts 1.12
import EngineOS.UI.Style 1.0
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Base" as PrefsBase
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Entries/Base" as Entry

// Live master brightness over OSC.
PrefsBase.FlickableTabContent {
    id: tab
    objectName: "maestroBrightnessTab"
    property QtObject model
    readonly property int global: model.available && typeof model.status.liveMaster === "number" ? model.status.liveMaster : -1
    readonly property bool canGlobal: model.available && model.status.armed

    content: [
        NativeSection {
            first: true
            label: "All fixtures"
            Entry.PrefsSliderEntry {
                id: globalSlider
                objectName: "maestroGlobalSlider"
                text: "Brightness"
                enabled: tab.canGlobal
                from: 10
                to: 100
                stepSize: 10
                snapMode: Slider.SnapAlways
                property int requested: -1
                function sendRequested() {
                    if (requested < 0) return
                    globalSend.stop()
                    tab.model.globalSet(requested)
                }
                sliderValue: pressed && requested >= 0 ? requested : Math.max(from, tab.global)
                sliderValueText: pressed ? Math.round(value) + " %" : tab.global < 0 ? "—" :
                    tab.global + (tab.model.status.liveMasterConfirmed ? " %" : " % (sent)")
                onSliderMoved: {
                    requested = Math.round(value)
                    globalSend.restart()
                }
                onPressedChanged: {
                    if (pressed) requested = -1
                    else if (globalSend.running) sendRequested()
                }
                Timer {
                    id: globalSend
                    interval: 250
                    onTriggered: globalSlider.sendRequested()
                }
            }
            NativeHint {
                text: "Live OSC brightness for the whole rig. Use Live → Motion, Wash or Environment for a single zone."
            }
        }
    ]
}
