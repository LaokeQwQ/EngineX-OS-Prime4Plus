import QtQuick 2.12
import QtQuick.Controls 2.5
import QtQuick.Layouts 1.12

Rectangle {
    id: root
    width: 720
    height: 460
    color: "#111923"
    property var state: ({})
    property string message: "Checking /data/enginex/rkb…"
    property bool busy: false

    function request(body) {
        if (body) root.busy = true
        var xhr = new XMLHttpRequest()
        xhr.open(body ? "POST" : "GET", "http://127.0.0.1:17847/" + (body ? "action" : "status"))
        if (body) xhr.setRequestHeader("Content-Type", "application/json")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            root.busy = false
            if (xhr.status !== 200) {
                root.message = xhr.responseText || "Helper unavailable"
                return
            }
            try {
                root.state = JSON.parse(xhr.responseText)
                if (root.state.active) {
                    root.message = "ACTIVE · " + (root.state.name || "Alternate OS")
                } else if (root.state.installed) {
                    root.message = "READY · " + (root.state.name || "Alternate OS")
                } else {
                    root.message = "NOT INSTALLED · " + (root.state.validationError || "Place validated launch.sh in /data/enginex/rkb")
                }
            } catch (e) {
                root.message = "Invalid status response"
            }
        }
        xhr.send(body ? JSON.stringify(body) : "")
    }

    Component.onCompleted: request(null)
    Timer {
        interval: 5000
        running: root.visible
        repeat: true
        onTriggered: root.request(null)
    }

    ColumnLayout {
        anchors.fill: parent
        anchors.margins: 24
        spacing: 14

        Label {
            text: "DUAL OS SWITCH"
            color: "white"
            font.pixelSize: 26
        }
        Label {
            text: root.message
            color: root.state.installed ? "#5ce7b0" : "#f6ad55"
            wrapMode: Text.Wrap
            Layout.fillWidth: true
        }
        Label {
            text: "Runtime directory: " + (root.state.runtimeDir || "/data/enginex/rkb") +
                  "  ·  Boot choice: " + (root.state.bootMode || "enginex") +
                  "  ·  Stop hook: " + (root.state.hasStopHook ? "present" : "none")
            color: "#b9c9df"
            wrapMode: Text.Wrap
            Layout.fillWidth: true
        }
        RowLayout {
            spacing: 10
            Button {
                text: "Switch to " + (root.state.name || "Alternate OS")
                enabled: !root.busy && !!root.state.installed && !root.state.active
                onClicked: root.request({ action: "start" })
            }
            Button {
                text: "Return to EngineX"
                enabled: !root.busy && !!root.state.active
                onClicked: root.request({ action: "stop" })
            }
        }
        RowLayout {
            spacing: 8
            Label { text: "On boot:"; color: "#b9c9df" }
            Button {
                text: "EngineX (default)"
                enabled: !root.busy && (root.state.bootMode || "enginex") !== "enginex"
                onClicked: root.request({ action: "set_boot_mode", bootMode: "enginex" })
            }
            Button {
                text: "Ask at boot (10s)"
                enabled: !root.busy && (root.state.bootMode || "enginex") !== "ask"
                onClicked: root.request({ action: "set_boot_mode", bootMode: "ask" })
            }
            Button {
                text: "Boot alternate"
                enabled: !root.busy && (root.state.bootMode || "enginex") !== "runtime"
                onClicked: root.request({ action: "set_boot_mode", bootMode: "runtime" })
            }
        }
        Label {
            visible: !!(root.state.lastError && root.state.lastError.length > 0)
            text: "Last error: " + (root.state.lastError || "")
            color: "#fc8181"
            wrapMode: Text.Wrap
            Layout.fillWidth: true
        }
        Label {
            text: "Launches only a root-owned, non-symlink executable /data/enginex/rkb/launch.sh that you installed yourself. Never alters bootloader, kernel, or SSH. Any crash or clean exit restores EngineX automatically."
            color: "#a2b2c8"
            wrapMode: Text.Wrap
            Layout.fillWidth: true
        }
        Item { Layout.fillHeight: true }
    }
}
