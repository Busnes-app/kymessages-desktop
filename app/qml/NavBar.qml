import QtQuick

// The three places: a bar along the bottom, or a rail down the left side.
Rectangle {
    id: root
    property bool rail: false
    property string current
    signal chosen(string place)
    implicitWidth: rail ? 84 : 320
    implicitHeight: 64
    color: Theme.bg

    Rectangle {
        color: Theme.line
        width: root.rail ? 1 : parent.width
        height: root.rail ? parent.height : 1
        anchors.right: parent.right
    }
    Grid {
        y: root.rail ? 12 : 1
        width: parent.width
        columns: root.rail ? 1 : 3
        spacing: root.rail ? 4 : 0
        Repeater {
            model: [
                { place: "chats", label: i18n("Chats"), icon: "messages-square" },
                { place: "search", label: i18n("Search"), icon: "search" },
                { place: "settings", label: i18n("Settings"), icon: "settings" }
            ]
            Press {
                id: cell
                required property var modelData
                readonly property bool active: root.current === modelData.place
                objectName: "nav-" + modelData.place
                role: Accessible.PageTab
                label: modelData.label
                Accessible.selected: active
                width: root.rail ? root.width - 1 : root.width / 3
                height: 62
                onClicked: root.chosen(modelData.place)
                Column {
                    anchors.centerIn: parent
                    spacing: 3
                    Rectangle {
                        anchors.horizontalCenter: parent.horizontalCenter
                        width: 52
                        height: 30
                        radius: 15
                        color: cell.active ? Theme.accentSoft : cell.hovered ? Theme.panelHover : "transparent"
                        Glyph { anchors.centerIn: parent; name: cell.modelData.icon; tint: cell.active ? Theme.accent : Theme.ink }
                        Rectangle {
                            visible: cell.modelData.place === "chats" && Core.unread > 0
                            anchors { right: parent.right; top: parent.top; rightMargin: 6; topMargin: 2 }
                            width: 9; height: 9; radius: 5
                            color: Theme.accent
                        }
                    }
                    Txt {
                        anchors.horizontalCenter: parent.horizontalCenter
                        text: cell.label
                        px: 12.5
                        color: cell.active ? Theme.inkStrong : Theme.ink
                        font.weight: cell.active ? Font.Medium : Font.Normal
                    }
                }
            }
        }
    }
}
