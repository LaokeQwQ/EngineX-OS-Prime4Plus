Loader {
	id: scRadarRows
	objectName: "EngineX_RadarPreview"
	Layout.fillWidth: true
	Layout.preferredHeight: root.scMinimalVisuals ? 44 : 88
	visible: root.scVocalRadar
	active: visible
	sourceComponent: Column {
		Component.onCompleted: { root.scGuidePanels++ }
		Component.onDestruction: {
			if (typeof root !== "undefined" && root && root.scGuidePanels > 0) root.scGuidePanels--
		}
		Repeater {
			model: root.scMinimalVisuals ? 1 : 2
			delegate: Item {
				id: radarRow
				width: parent.width
				height: 44
				readonly property int deck: index === 0 ? root.scGuideA : root.scGuideB
				readonly property bool hasVoice: root.scGuideVoice(deck).length > 0
				Text {
					objectName: "EngineX_RadarStatus" + (index === 0 ? "A" : "B")
					anchors.left: parent.left
					anchors.leftMargin: 24
					anchors.right: radarStrip.left
					anchors.rightMargin: 12
					anchors.verticalCenter: parent.verticalCenter
					text: (root.scMinimalVisuals ? "" : "D" + radarRow.deck + "   ") + root.scGuideStatus(radarRow.deck)
					textFormat: Text.PlainText
					elide: Text.ElideRight
					font.pixelSize: 20
					fontSizeMode: Text.HorizontalFit
					minimumPixelSize: 16
					color: radarRow.hasVoice ? "#bde4dc" : "#ffbe65"
				}
				Item {
					id: radarStrip
					anchors.right: parent.right
					anchors.rightMargin: 24
					anchors.verticalCenter: parent.verticalCenter
					width: radarRow.hasVoice ? Math.floor(parent.width * 0.46) : 0
					height: 18
					Repeater {
						model: radarRow.hasVoice ? root.scRadarBars : 0
						delegate: Rectangle {
							x: Math.floor(radarStrip.width * index / root.scRadarBars)
							width: Math.max(1, Math.floor(radarStrip.width * (index + 1) / root.scRadarBars) - x - 2)
							height: radarStrip.height
							color: root.scGuideColor(radarRow.deck, index)
						}
					}
				}
			}
		}
	}
}
