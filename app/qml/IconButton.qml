import QtQuick
import QtQuick.Controls

// A 44px icon button. `label` is its accessible name and tooltip.
Press {
    id: root
    property string icon
    property color tint: Theme.inkStrong
    property bool filled: false
    implicitWidth: 44
    implicitHeight: 44
    corner: 22

    Rectangle {
        anchors.fill: parent
        anchors.margins: 2
        radius: width / 2
        color: root.filled ? Theme.accent : root.hovered || root.pressed ? Theme.panelHover : "transparent"
    }
    Glyph {
        anchors.centerIn: parent
        name: root.icon
        tint: root.filled ? Theme.onAccent : root.tint
    }
    ToolTip.visible: root.hovered && root.label !== ""
    ToolTip.delay: 600
    ToolTip.text: root.label
}
