import QtQuick 2.12
import UIKit.Style 1.0

QtObject {
    readonly property color surface: Style.surface01Color
    readonly property bool lightMode: 0.2126 * surface.r + 0.7152 * surface.g + 0.0722 * surface.b > 0.5
}
