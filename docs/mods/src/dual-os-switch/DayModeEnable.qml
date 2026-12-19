import QtQuick
import Planck 1.0
import UIKit.Style
import "Base"

Row {
    id: dayAndDualOsRow
    width: 256 * 2 + 24
    height: 104
    spacing: 24

    CCButtonEntry {
        text: (Math.scI18n ? Math.scI18n.t("Day Mode") : "Day Mode")
        icon.source: "qrc:/Skins/UIKit/Icons/DayMode.png"
        checked: Style.theme === Style.Theme.Light
        onClicked: Style.toggleTheme()
    }

    Rectangle {
        id: dualOsTile
        objectName: "ControlCenter_DualOSSwitch"
        width: 256
        height: 104
        radius: 16
        property bool installed: false
        property bool active: false
        property bool switching: false
        property string targetName: "Dual OS"
        property string detailText: "Checking…"

        color: switching ? "#009bb5" : (dualOsTap.pressed && installed ? "#007a94" : (installed ? "#153243" : "#222933"))
        border {
            width: 2
            color: switching ? "#7ef0ff" : (installed ? "#00c3e3" : "#4b5563")
        }

        function pollStatus() {
            var xhr = new XMLHttpRequest()
            xhr.open("GET", "http://127.0.0.1:17847/status")
            xhr.onreadystatechange = function() {
                if (xhr.readyState !== XMLHttpRequest.DONE) return
                if (xhr.status !== 200) {
                    dualOsTile.installed = false
                    dualOsTile.active = false
                    dualOsTile.detailText = "Helper offline"
                    return
                }
                try {
                    var v = JSON.parse(xhr.responseText)
                    dualOsTile.installed = !!(v && v.installed)
                    dualOsTile.active = !!(v && v.active)
                    dualOsTile.targetName = (v && v.name) ? String(v.name) : "Dual OS"
                    if (!dualOsTile.switching) {
                        if (dualOsTile.active) dualOsTile.detailText = "Active"
                        else if (dualOsTile.installed) dualOsTile.detailText = dualOsTile.targetName
                        else dualOsTile.detailText = "Not installed"
                    }
                } catch (e) {
                    dualOsTile.installed = false
                    dualOsTile.detailText = "Status error"
                }
            }
            xhr.send("")
        }

        function requestSwitch() {
            if (switching) return
            if (!installed) {
                pollStatus()
                return
            }
            var msg = "Switch to " + targetName + "? Playback will stop."
            var doStart = function() {
                dualOsTile.switching = true
                dualOsTile.detailText = "Switching…"
                resetTimer.restart()
                var xhr = new XMLHttpRequest()
                xhr.open("POST", "http://127.0.0.1:17847/action")
                xhr.setRequestHeader("Content-Type", "application/json")
                xhr.onreadystatechange = function() {
                    if (xhr.readyState !== XMLHttpRequest.DONE) return
                    if (xhr.status !== 200) {
                        dualOsTile.switching = false
                        dualOsTile.detailText = "Switch refused"
                        return
                    }
                    try {
                        var v = JSON.parse(xhr.responseText)
                        if (!(v && v.active)) {
                            dualOsTile.switching = false
                            dualOsTile.detailText = "Switch failed"
                        }
                    } catch (e) {
                        dualOsTile.switching = false
                        dualOsTile.detailText = "Switch failed"
                    }
                }
                xhr.send(JSON.stringify({ action: "start" }))
            }
            if (typeof PlanckGUI !== "undefined" && PlanckGUI && PlanckGUI.views && PlanckGUI.views.prompts) {
                var prompt = PlanckGUI.views.prompts.post({
                    type: Prompt.Warning,
                    message: msg,
                    options: Prompt.Cancel | Prompt.Ok
                })
                prompt.finished.connect(function(role) {
                    if (role === Prompt.AcceptRole) doStart()
                })
            } else {
                doStart()
            }
        }

        Timer {
            id: resetTimer
            interval: 25000
            onTriggered: {
                dualOsTile.switching = false
                dualOsTile.pollStatus()
            }
        }

        Component.onCompleted: pollStatus()
        onVisibleChanged: if (visible) pollStatus()

        Column {
            anchors.centerIn: parent
            spacing: 6
            width: parent.width - 20

            Text {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                elide: Text.ElideRight
                text: "Dual OS"
                font: Style.fontH3
                color: "#ffffff"
            }

            Text {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                elide: Text.ElideRight
                text: dualOsTile.detailText
                font.pixelSize: 15
                font.bold: true
                color: dualOsTile.installed ? "#7ef0ff" : "#9ca3af"
            }
        }

        MouseArea {
            id: dualOsTap
            anchors.fill: parent
            onClicked: dualOsTile.requestSwitch()
        }
    }
}
