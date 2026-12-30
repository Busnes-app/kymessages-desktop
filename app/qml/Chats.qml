import QtQuick
import QtQuick.Controls
import "format.js" as Format

// The list of chats.
Item {
    id: root
    property alias rooms: list.model
    property string current
    signal opened(string room)
    signal add

    function preview(room) {
        const last = room.last
        if (!last) return room.topic || i18n("No messages yet")
        if (last.state === "deleted") return i18n("Message deleted")
        if (last.state === "waiting") return i18n("Waiting for the key to this message")
        if (last.state === "failed") return i18n("A message this device cannot read")
        const text = last.body || i18np("%1 file", "%1 files", last.files)
        if (last.sender === Core.state.account?.id) return i18nc("the user's own last message", "You: %1", text)
        return room.kind === "dm" ? text : i18nc("sender: message", "%1: %2", last.sender_name, text)
    }

    Item {
        id: head
        width: parent.width
        height: 60
        Column {
            anchors { left: parent.left; right: parent.right; leftMargin: 16; rightMargin: 64; verticalCenter: parent.verticalCenter }
            Txt { text: i18n("Chats"); px: 22; font.weight: Font.Bold; color: Theme.inkStrong; Accessible.role: Accessible.Heading }
            // Which server this account is on.
            Txt { objectName: "serverName"; visible: text !== ""; width: parent.width; text: Core.state.demo ? "" : (Core.state.server ?? "").replace("https://", ""); font.family: Theme.mono; px: 12; elide: Text.ElideMiddle; wrapMode: Text.NoWrap }
        }
        IconButton { objectName: "newChat"; anchors { right: parent.right; rightMargin: 10; verticalCenter: parent.verticalCenter } icon: "plus"; filled: true; label: i18n("New chat"); onClicked: root.add() }
    }
    ListView {
        id: list
        objectName: "roomList"
        anchors { left: parent.left; right: parent.right; top: head.bottom; bottom: parent.bottom }
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        ScrollBar.vertical: Bar {}
        delegate: Press {
            id: item
            required property var row
            readonly property bool active: row.id === root.current
            readonly property bool unread: row.unread_count > 0
            objectName: "room-" + row.name
            width: list.width
            height: Math.max(68, words.implicitHeight + 20)
            corner: 10
            role: Accessible.ListItem
            label: (unread ? i18np("%2, %1 unread message", "%2, %1 unread messages", row.unread_count, row.name) : row.name) + ". " + root.preview(row)
            onClicked: root.opened(row.id)

            Rectangle {
                anchors { fill: parent; leftMargin: 8; rightMargin: 8; topMargin: 2; bottomMargin: 2 }
                radius: 10
                color: item.active ? Theme.accentSoft : item.hovered ? Theme.panelHover : "transparent"
            }
            Avatar {
                id: face
                x: 18
                anchors.verticalCenter: parent.verticalCenter
                name: item.row.name
                icon: item.row.kind === "dm" ? "" : item.row.is_private ? "lock" : "hash"
                color: item.active ? Theme.panel : Theme.accentSoft
            }
            Column {
                id: words
                anchors { left: face.right; right: parent.right; leftMargin: 12; rightMargin: 20; verticalCenter: parent.verticalCenter }
                spacing: 3
                Row {
                    width: parent.width
                    spacing: 8
                    Txt { width: parent.width - time.width - 8; text: item.row.name; px: 15.5; color: Theme.inkStrong; font.weight: item.unread ? Font.Bold : Font.Medium; wrapMode: Text.NoWrap; elide: Text.ElideRight }
                    Txt { id: time; anchors.baseline: undefined; text: item.row.last ? Format.when(item.row.last.created) : ""; px: 12; color: item.unread ? Theme.accent : Theme.muted; wrapMode: Text.NoWrap }
                }
                Row {
                    width: parent.width
                    spacing: 8
                    Txt { width: parent.width - (badge.visible ? badge.width + 8 : 0); text: root.preview(item.row).replace(/\s+/g, " "); px: 13.5; color: item.unread ? Theme.inkStrong : Theme.muted; wrapMode: Text.NoWrap; elide: Text.ElideRight }
                    Rectangle {
                        id: badge
                        visible: item.unread
                        width: Math.max(20, count.implicitWidth + 12)
                        height: 20
                        radius: 10
                        color: Theme.accent
                        Txt { id: count; anchors.centerIn: parent; text: item.row.unread_count > 99 ? "99+" : item.row.unread_count; px: 12; color: Theme.onAccent; font.weight: Font.DemiBold }
                    }
                }
            }
        }
        Txt {
            anchors { left: parent.left; right: parent.right; top: parent.top; margins: 24 }
            visible: list.count === 0
            horizontalAlignment: Text.AlignHCenter
            text: i18n("No chats yet. Use + to start one.")
        }
    }
}
