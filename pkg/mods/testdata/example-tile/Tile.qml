import QtQuick
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/ControlCenter/Entries/Base"

// Stock's own button, so it follows Day Mode and looks like the tiles around it.
CCButtonEntry {
    property int taps: 0
    text: taps ? "Tapped " + taps : "Example"
    icon.source: "qrc:/Skins/UIKit/Icons/Quantise.png"
    checked: taps % 2 === 1
    onClicked: taps += 1
}
