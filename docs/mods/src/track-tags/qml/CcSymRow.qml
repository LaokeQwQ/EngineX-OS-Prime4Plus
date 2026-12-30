import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.22.0: a row of tag symbols, or the two kinds of brackets.
Row {
    id: sy
    property var r: null
    property string sys: ""
    property string cur: ""
    property string name: ""
    property int h: 52
    property int width_: 60
    signal picked(string m)
    spacing: 8
    Repeater {
        model: sy.sys === "bracket" ? ["[", "("] : ["#", "!", "@", "$", "%", "^", "&"]
        delegate: CcBtn {
            objectName: sy.name + modelData
            width: sy.width_; height: sy.h; px: 22; r: sy.r
            on: sy.cur === modelData
            label: modelData === "[" ? "[ ]" : (modelData === "(" ? "( )" : modelData)
            onTapped: sy.picked(modelData)
        }
    }
}
