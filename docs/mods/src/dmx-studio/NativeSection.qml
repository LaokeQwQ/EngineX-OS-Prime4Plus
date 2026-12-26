import QtQuick 2.12
import QtQuick.Layouts 1.12
import EngineOS.UI.Style 1.0

// A group of settings rows under a heading, like Engine's own Section, with room above the
// heading so it reads as the start of a group instead of a caption of the row above it,
// and the heading text in line with the row text.
ColumnLayout {
    id: section
    property string label
    property bool labelVisible: label.length > 0
    property bool first: false   // the first group of a sub-tab sits closer to the tab bar
    Layout.fillWidth: true
    Layout.preferredWidth: 540
    spacing: 4

    Item {
        // Space above a group without heading, such as the buttons at the end of a sub-tab.
        visible: !section.labelVisible && !section.first
        Layout.preferredHeight: 20
    }
    Text {
        objectName: "NativeSectionHeading"
        Layout.fillWidth: true
        visible: section.labelVisible
        text: section.label
        topPadding: section.first ? 14 : 28
        bottomPadding: 6
        leftPadding: 24
        rightPadding: 24
        elide: Text.ElideRight
        color: Style.font02Color
        font.family: Style.fontH3.family
        font.pixelSize: Style.fontH3.pixelSize
        font.capitalization: Font.AllUppercase
        font.letterSpacing: 0.5
    }
}
