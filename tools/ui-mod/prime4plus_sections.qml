Flickable {
    // The control center owns this Flickable (including its encoder and scrollbar).
    // Only its body scrolls. A page with no sections stays stock-sized.
    property var scSections: []
    property var scSectionTitles: scSections
    property int scSection: 0
    readonly property bool scGrouped: scSections.length > 1
    readonly property bool scPending: scGrouped && !root.scUiLoaded
    readonly property bool scWarning: scGrouped && root.scPerfSettingsUnsaved
    readonly property int scBarHeight: scGrouped ? 60 + (scWarning || scPending ? 40 : 0) : 0
    function scSelectSection(n) {
        if (n < 0 || n >= scSections.length) return
        cancelFlick()
        contentY = originY
        scSection = n
    }
    Loader {
        y: flickable.contentY
        z: 100
        width: flickable.width
        height: flickable.scBarHeight
        active: flickable.scGrouped && flickable.scBuilt
        sourceComponent: Rectangle {
            objectName: "EngineX_Sections"
            color: "#070909"
            Row {
                id: scNav
                width: parent.width
                height: 54
                Repeater {
                    model: flickable.scSections
                    delegate: Rectangle {
                        readonly property bool current: index === flickable.scSection
                        width: scNav.width / flickable.scSections.length
                        height: scNav.height
                        color: navTap.pressed ? "#303637" : current ? "#14261f" : "#121414"
                        Rectangle {
                            anchors.bottom: parent.bottom
                            width: parent.width; height: 4
                            visible: parent.current
                            color: "#00de85"
                        }
                        Text {
                            anchors.fill: parent
                            anchors.leftMargin: 7; anchors.rightMargin: 7
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                            color: parent.current ? "#13ed95" : "#d0d5d4"
                            font.pixelSize: 21; font.bold: parent.current
                            fontSizeMode: Text.HorizontalFit; minimumPixelSize: 16
                            elide: Text.ElideRight
                            text: flickable.scSectionTitles[index] || modelData
                        }
                        MouseArea {
                            id: navTap
                            objectName: "EngineX_Group_" + index
                            anchors.fill: parent
                            preventStealing: true
                            onClicked: flickable.scSelectSection(index)
                        }
                    }
                }
            }
            Text {
                anchors.top: scNav.bottom
                width: parent.width; height: 40
                visible: flickable.scWarning || flickable.scPending
                leftPadding: 24; rightPadding: 24
                color: "#ffbe65"
                verticalAlignment: Text.AlignVCenter
                font.pixelSize: 19; fontSizeMode: Text.HorizontalFit
                text: flickable.scPending ? root.scT("Loading…") : root.scT("Settings are in memory only. Check free space before restarting.")
            }
        }
    }
}
