import QtQuick
import QtQuick.Controls

// A thin scroll bar.
ScrollBar {
    id: root
    policy: ScrollBar.AsNeeded
    visible: size < 1
    padding: 2
    implicitWidth: 10
    background: null
    contentItem: Rectangle {
        implicitWidth: 6
        radius: 3
        color: root.pressed ? Theme.accent : Theme.muted
        opacity: root.active ? 0.8 : 0.35
    }
}
