import QtQuick 2.12
import QtQuick.Controls 2.12
import EngineOS.UI.Style 1.0

PrefsEntry {
    id: entry
    property alias snapMode: slider.snapMode
    property alias stepSize: slider.stepSize
    property alias from: slider.from
    property alias to: slider.to
    property alias value: slider.value
    property alias pressed: slider.pressed
    property real sliderValue: 0
    property string sliderValueText: ""
    signal sliderMoved()
    Slider {
        id: slider
        objectName: "ControlCenterSlider"
        anchors { right: valueText.left; rightMargin: 8; verticalCenter: parent.verticalCenter }
        width: 250
        value: entry.sliderValue
        onMoved: entry.sliderMoved()
    }
    Text {
        id: valueText
        anchors { right: parent.right; rightMargin: 24; verticalCenter: parent.verticalCenter }
        width: 142
        horizontalAlignment: Text.AlignHCenter
        text: entry.sliderValueText
        font: Style.fontH2
        color: Style.font01Color
    }
}
