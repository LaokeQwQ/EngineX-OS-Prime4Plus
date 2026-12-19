import QtQuick 2.12
import Planck 1.0
import airQuick 1.0
import EngineOS.UI.Style 1.0

Item {
    id: hwCheckRoot
    objectName: "EngineX_HardwareCheckHost"
    anchors.fill: parent
    z: 10000

    // Preserve stock HardwareCheck root properties and visual element verbatim.
    property bool wifiCheckResult: true
    property bool sdCardCheckResult: true

    Rectangle {
        anchors.fill: parent
        color: Style.base01Color
        visible: false // (!wifiCheckResult) || (!sdCardCheckResult)

        Text {
            anchors.centerIn: parent
            verticalAlignment: Text.AlignVCenter
            horizontalAlignment: Text.AlignHCenter

            property AIRFont messageFont: AIRFont {
                pointSizeF: 38
                family: root.robotoRegularFontLoader.name
            }

            font: messageFont.font
            color: Style.font02Color

            property string wifiString: hwCheckRoot.wifiCheckResult ? "" : "Wifi does not work"
            property string sdString: hwCheckRoot.sdCardCheckResult ? "" : "SD cards may not work properly"

            text: "Hardware issue detected:\n" + [sdString, wifiString].join("\n").trim() + "\nTouch to continue"
        }

        MouseArea {
            anchors.fill: parent
            onClicked: parent.visible = false
        }
    }

    // Optional Dual OS boot-time choice (only shown once per boot when bootMode === "ask"
    // and a validated runtime is installed under /data/enginex/rkb).
    property string bootTargetName: "Dual OS"
    property int bootRemaining: 10
    property bool bootSwitching: false

    Timer {
        id: bootCheckTimer
        interval: 1500
        repeat: false
        running: true
        onTriggered: {
            var xhr = new XMLHttpRequest()
            xhr.open("POST", "http://127.0.0.1:17847/action")
            xhr.setRequestHeader("Content-Type", "application/json")
            xhr.onreadystatechange = function() {
                if (xhr.readyState !== XMLHttpRequest.DONE || xhr.status !== 200) return
                try {
                    var v = JSON.parse(xhr.responseText)
                    if (v && v.show) {
                        hwCheckRoot.bootTargetName = v.name ? String(v.name) : "Dual OS"
                        hwCheckRoot.bootRemaining = (v.countdownSec >= 5 && v.countdownSec <= 30) ? v.countdownSec : 10
                        bootPopup.opened = true
                        bootCountdown.start()
                    }
                } catch (e) {}
            }
            xhr.send(JSON.stringify({ action: "claim_boot_prompt" }))
        }
    }

    Timer {
        id: bootCountdown
        interval: 1000
        repeat: true
        onTriggered: {
            if (hwCheckRoot.bootSwitching) {
                stop()
                return
            }
            if (hwCheckRoot.bootRemaining <= 1) {
                stop()
                bootPopup.opened = false
                return
            }
            hwCheckRoot.bootRemaining -= 1
        }
    }

    Rectangle {
        id: bootPopup
        objectName: "DualOS_BootChoicePopup"
        property bool opened: false
        anchors.fill: parent
        visible: opened
        color: "#b0000000"
        z: 10001

        MouseArea {
            anchors.fill: parent
            enabled: !hwCheckRoot.bootSwitching
            onClicked: {
                bootCountdown.stop()
                bootPopup.opened = false
            }
        }

        Rectangle {
            anchors.centerIn: parent
            width: Math.min(560, parent.width - 48)
            height: cardCol.implicitHeight + 40
            color: "#111923"
            radius: 14
            border.color: "#00c3e3"
            border.width: 2

            MouseArea { anchors.fill: parent }

            Column {
                id: cardCol
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                anchors.margins: 20
                spacing: 16

                Text {
                    width: parent.width
                    horizontalAlignment: Text.AlignHCenter
                    text: "Choose Operating System"
                    color: "#ffffff"
                    font.pixelSize: 24
                    font.bold: true
                }

                Text {
                    width: parent.width
                    horizontalAlignment: Text.AlignHCenter
                    wrapMode: Text.Wrap
                    text: hwCheckRoot.bootSwitching
                        ? "Switching to " + hwCheckRoot.bootTargetName + "…"
                        : "Stay in EngineX OS or switch to " + hwCheckRoot.bootTargetName + "."
                    color: "#b9c9df"
                    font.pixelSize: 17
                }

                Row {
                    width: parent.width
                    spacing: 16
                    readonly property real btnW: Math.floor((width - spacing) / 2)

                    Rectangle {
                        objectName: "DualOS_BootChoice_Stay"
                        width: parent.btnW
                        height: 54
                        radius: 10
                        color: stayTap.pressed ? "#334155" : "#1e293b"
                        border.color: "#64748b"
                        border.width: 1
                        Text {
                            anchors.centerIn: parent
                            text: "EngineX OS (" + hwCheckRoot.bootRemaining + "s)"
                            color: "#ffffff"
                            font.pixelSize: 17
                            font.bold: true
                        }
                        MouseArea {
                            id: stayTap
                            anchors.fill: parent
                            enabled: !hwCheckRoot.bootSwitching
                            onClicked: {
                                bootCountdown.stop()
                                bootPopup.opened = false
                            }
                        }
                    }

                    Rectangle {
                        objectName: "DualOS_BootChoice_Switch"
                        width: parent.btnW
                        height: 54
                        radius: 10
                        color: swTap.pressed ? "#007a94" : "#00a6c7"
                        Text {
                            anchors.centerIn: parent
                            width: parent.width - 16
                            horizontalAlignment: Text.AlignHCenter
                            elide: Text.ElideRight
                            text: hwCheckRoot.bootTargetName
                            color: "#0b1118"
                            font.pixelSize: 17
                            font.bold: true
                        }
                        MouseArea {
                            id: swTap
                            anchors.fill: parent
                            enabled: !hwCheckRoot.bootSwitching
                            onClicked: {
                                hwCheckRoot.bootSwitching = true
                                bootCountdown.stop()
                                var xhr = new XMLHttpRequest()
                                xhr.open("POST", "http://127.0.0.1:17847/action")
                                xhr.setRequestHeader("Content-Type", "application/json")
                                xhr.onreadystatechange = function() {
                                    if (xhr.readyState !== XMLHttpRequest.DONE) return
                                    if (xhr.status !== 200) {
                                        hwCheckRoot.bootSwitching = false
                                        bootPopup.opened = false
                                    }
                                }
                                xhr.send(JSON.stringify({ action: "start" }))
                            }
                        }
                    }
                }
            }
        }
    }
}
