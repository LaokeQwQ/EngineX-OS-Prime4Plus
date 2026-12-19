import QtQuick 2.12
import QtQuick.Layouts 1.12
import QtQuick.Controls.Basic 2.12 as QuickControls
import EngineOS.UI.Controls 1.0
import EngineOS.UI.Style 1.0

PrefsEntry {
    id: entry

    property real spacing: 6
    property int entryWidth: narrow
        ? PrefsComponentSizes.ListEntryButton.Small
        : PrefsComponentSizes.ListEntryButton.Default
    property int rightMargin: 24

    property var values
    property var currentValue
    signal selected(int index)

    Repeater {
        id: scMeasure
        model: entry.values
        Text { visible: false; font: Style.fontH2; text: (typeof root !== "undefined" && root && root.scT) ? root.scT(modelData) : modelData }
    }
    readonly property int scCount: entry.values ? entry.values.length : 0
    readonly property var scNeed: {
        const out = []
        for (let i = 0; i < scCount && scMeasure.count === scCount; ++i)
            out.push(Math.max(54, Math.ceil(scMeasure.itemAt(i).implicitWidth) + 26))
        return out
    }
    readonly property real scMaxNeed: scNeed.length ? Math.max.apply(null, scNeed) : 0
    readonly property real scAvailWidth: Math.max(180, entry.width - Math.min(entry.width * 0.44, entry.scLabelWidth + 44) - entry.rightMargin)
    readonly property real scGaps: Math.max(0, scCount - 1) * entry.spacing
    readonly property real scUniformWidth: Math.max(entry.entryWidth, scMaxNeed)
    readonly property real scFixedRowWidth: scCount * scUniformWidth + scGaps
    readonly property real scCompactRowWidth: scNeed.reduce(function (a, b) { return a + b }, 0) + scGaps
    readonly property real scSpinNeed: Math.max(220, scMaxNeed + 108)
    readonly property bool scForcedSpin: scCount > 8 || (narrow && scCount > 4)
    readonly property bool scSpinBeside: scForcedSpin || (scFixedRowWidth > scAvailWidth && scCompactRowWidth > scAvailWidth)
    readonly property real scBesideControl: scSpinBeside ? Math.min(Math.floor(scAvailWidth), scSpinNeed) : (scFixedRowWidth > scAvailWidth ? scCompactRowWidth : scFixedRowWidth)
    readonly property bool scLabelCut: entry.width > 0 && entry.scLabelWidth > Math.max(80, entry.width - 48 - (scBesideControl + 16))
    readonly property bool scStacked: entry.width > 0 && scCount > 1 && ((scSpinBeside && scSpinNeed > Math.floor(scAvailWidth)) || scLabelCut)
    readonly property real scLineWidth: scStacked ? Math.max(180, entry.width - entry.rightMargin - 24) : scAvailWidth
    readonly property bool scUseSpinBox: scForcedSpin || (scFixedRowWidth > scLineWidth && scCompactRowWidth > scLineWidth)
    readonly property bool scCompactRow: !scUseSpinBox && scFixedRowWidth > scLineWidth
    readonly property real scSpinWidth: Math.min(Math.floor(scLineWidth), scSpinNeed)
    scLineShift: scStacked ? PrefsComponentSizes.Heights.Default / 2 : 0
    Layout.preferredHeight: scStacked ? 2 * PrefsComponentSizes.Heights.Default : PrefsComponentSizes.Heights.Default
    scRightReserve: entry.width > 0 ? (scUseSpinBox ? scSpinWidth : (scCompactRow ? scCompactRowWidth : scFixedRowWidth)) + 16 : 0
    property int style: scUseSpinBox ? ListEntryStyles.Style.SpinBox : ListEntryStyles.Style.Row

    property int defaultIndex: -1

    Loader {
        anchors {
            verticalCenter: parent.verticalCenter
            verticalCenterOffset: entry.scLineShift
            right: parent.right
            rightMargin: entry.rightMargin
        }
        height: entry.scStacked ? PrefsComponentSizes.Heights.Default : parent.height
        sourceComponent: {
            switch (entry.style) {
                case ListEntryStyles.Style.Row:
                    return entry.row
                case ListEntryStyles.Style.SpinBox:
                    return entry.spinBox
            }
        }
    }

    property Component row: Component {
        Row {
            id: control
            height: parent.height
            spacing: entry.spacing

            QuickControls.ButtonGroup {
                buttons: control.children
                exclusive: defaultIndex === -1
            }

            Repeater {
                id: repeater
                model: entry.values

                Button {
                    objectName: "ListEntryButton"
                    function isSelected(value) {
                        if (typeof entry.currentValue === "string") {
                            return entry.currentValue === value
                        }
                        return entry.currentValue && entry.currentValue.includes(value)
                    }
					text: root.scT(modelData)
                    anchors.verticalCenter: parent.verticalCenter
                    width: entry.scCompactRow ? (entry.scNeed[index] || entry.scUniformWidth) : entry.scUniformWidth
                    down: pressed || isSelected(modelData) // using checked instead does not update the binding correctly
                    onClicked: {
                        // Required to compare entry.currentValue == text rather than checked
                        // as checked is false in this event handler.
                        if(isSelected(modelData) && entry.defaultIndex >= 0) {
                            entry.selected(entry.defaultIndex)
                        } else {
                            entry.selected(index)
                        }
                    }
                    visible: text.length > 0
                    opacity: enabled ? 1.0 : 0.3
                    background: Rectangle {
                        readonly property bool chosen: parent.isSelected(modelData)
                        radius: 6
                        color: chosen ? Qt.rgba(Style.active02Color.r, Style.active02Color.g, Style.active02Color.b, 0.16)
                                      : parent.pressed ? Qt.rgba(1, 1, 1, 0.12) : Qt.rgba(1, 1, 1, 0.05)
                        border.width: chosen ? 1 : 0
                        border.color: Style.active02Color
                    }
                }
            }
        }
    }

    property Component spinBox: Component {
        QuickControls.SpinBox {
            id: control
            width: entry.scSpinWidth
            height: parent.height
            font: Style.fontH2
            value: valueFromText(entry.currentValue)
            onValueModified: entry.selected(value)
            from: 0
            to: Math.max(0, entry.values.length - 1)
            wrap: true
            textFromValue: function (value) {
                if (entry.values[value] === "") {
                    return "None"
                }
                return entry.values[value]
            }
            valueFromText: function (text) {
                if (text === undefined || text === null) return 0
                const needle = String(text).toLowerCase()
                for (let i = 0; i < entry.values.length; ++i) {
                    if (String(entry.values[i]).toLowerCase() === needle) {
                        return i
                    }
                }
                return value
            }
            background: null
            contentItem: Item {
                Text {
                    objectName: "valueItem"
                    x: 0
                    width: parent.width
                    height: parent.height
                    elide: Text.ElideRight
					text: root.scT(control.textFromValue(control.value, control.locale))
                    font: control.font
                    color: Style.font01Color
                    horizontalAlignment: Qt.AlignHCenter
                    verticalAlignment: Qt.AlignVCenter
                }
            }
            down.indicator: Rectangle {
                objectName: "decButton"
                x: 0
                width: 48
                anchors {
                    top: parent.top
                    bottom: parent.bottom
                    margins: 8
                }
                radius: 6
                color: Style.surface03Color

                Text {
                    anchors.fill: parent
                    text: "-"
                    font: Style.fontH0
                    color: {
                        if (!parent.enabled) {
                            Style.disabled01Color
                        } else if (control.down.pressed) {
                            Style.active02Color
                        } else {
                            Style.font01Color
                        }
                    }
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
            }
            up.indicator: Rectangle {
                objectName: "incButton"
                x: control.width - width
                width: 48
                anchors {
                    top: parent.top
                    bottom: parent.bottom
                    margins: 8
                }
                radius: 6
                color: Style.surface03Color

                Text {
                    anchors.fill: parent
                    text: "+"
                    font: Style.fontH0
                    color: {
                        if (!parent.enabled) {
                            Style.disabled01Color
                        } else if (control.up.pressed) {
                            Style.active02Color
                        } else {
                            Style.font01Color
                        }
                    }
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
            }
        }
    }
}
