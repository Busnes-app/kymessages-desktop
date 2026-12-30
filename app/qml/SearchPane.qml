import QtQuick
import QtQuick.Controls
import "format.js" as Format

// Search in the messages held on this device.
Item {
    id: root
    objectName: "searchPane"
    signal opened(string room, string message)
    signal failed(string text)
    property bool searched: false
    property string asked

    function run() {
        const text = query.text.trim()
        asked = text
        if (!text) {
            hits.load([])
            searched = false
            return
        }
        Core.call("search", { query: text }, (found, failure) => {
            if (asked !== text) return // a newer search is under way
            if (failure) { asked = ""; return root.failed(failure.message) }
            hits.load(found.map(h => ({ id: h.message.id, room_name: h.room_name, message: h.message })))
            searched = true
        })
    }
    function focusField() { query.input.forceActiveFocus() }

    Column {
        id: head
        x: 16
        y: 14
        width: parent.width - 32
        spacing: 12
        Txt { text: i18n("Search"); px: 22; font.weight: Font.Bold; color: Theme.inkStrong; Accessible.role: Accessible.Heading }
        Field { id: query; objectName: "query"; width: parent.width; placeholder: i18n("Search messages"); onAccepted: if (wait.running || text.trim() !== root.asked) { wait.stop(); root.run() } input.onTextChanged: wait.restart() }
        Txt { width: parent.width; px: 13; color: Theme.muted; text: i18n("Searches the messages on this device. What you type here never leaves it.") }
    }
    Timer { id: wait; interval: 250; onTriggered: root.run() }
    ListView {
        id: list
        objectName: "hits"
        anchors { left: parent.left; right: parent.right; top: head.bottom; bottom: parent.bottom; topMargin: 10 }
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        ScrollBar.vertical: Bar {}
        model: RowModel { id: hits }
        delegate: Press {
            id: hit
            required property var row
            width: list.width
            height: words.implicitHeight + 24
            role: Accessible.ListItem
            label: row.room_name + ", " + row.message.sender_name + ": " + row.message.body
            onClicked: root.opened(row.message.room, row.message.id)
            Rectangle { anchors { fill: parent; leftMargin: 8; rightMargin: 8 } radius: 10; color: hit.hovered ? Theme.panelHover : "transparent" }
            Column {
                id: words
                x: 20
                y: 12
                width: parent.width - 40
                spacing: 3
                Row {
                    width: parent.width
                    spacing: 8
                    Txt { width: parent.width - at.width - 8; text: hit.row.room_name; px: 13; font.weight: Font.DemiBold; color: Theme.accent; wrapMode: Text.NoWrap; elide: Text.ElideRight }
                    Txt { id: at; text: Format.when(hit.row.message.created); px: 12; color: Theme.muted; wrapMode: Text.NoWrap }
                }
                Txt { width: parent.width; maximumLineCount: 3; elide: Text.ElideRight; px: 14.5; color: Theme.inkStrong; text: hit.row.message.sender_name + ": " + (hit.row.message.body || (hit.row.message.files ?? []).map(f => f.name).join(", ")) }
            }
        }
        Txt { anchors { left: parent.left; right: parent.right; top: parent.top; margins: 24 } visible: root.searched && list.count === 0; horizontalAlignment: Text.AlignHCenter; text: i18n("No matching messages.") }
    }
}
