import QtQuick

// The keyboard focus outline around its parent.
Rectangle {
    property real corner: 0
    anchors.fill: parent
    anchors.margins: -2
    radius: corner + 2
    color: "transparent"
    border.width: 2
    border.color: Theme.accent
    visible: parent && parent.activeFocus
}
