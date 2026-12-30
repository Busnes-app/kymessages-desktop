import QtQuick
import "format.js" as Format

// One message, with everything it needs from Conversation's rows:
// the core's message plus mine, head, day, quote, replies.
Item {
    id: root
    required property var row
    property bool lit: false
    signal menu
    signal thread
    signal react(string emoji, bool on)
    signal save(int index)

    readonly property bool readable: row.state === "read"
    height: column.implicitHeight + (row.head ? 12 : 3)
    Accessible.role: Accessible.ListItem
    Accessible.name: (row.mine ? i18n("You") : row.sender_name) + ", " + Format.time(row.created) + ". " + body.plain

    Column {
        id: column
        anchors { left: parent.left; right: parent.right; bottom: parent.bottom; leftMargin: 12; rightMargin: 12 }
        spacing: 4

        Txt {
            visible: root.row.day !== ""
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            topPadding: 12
            bottomPadding: 6
            text: root.row.day
            px: 12.5
            color: Theme.muted
        }
        Row {
            anchors.right: root.row.mine ? parent.right : undefined
            layoutDirection: root.row.mine ? Qt.RightToLeft : Qt.LeftToRight
            spacing: 6

            Avatar { visible: !root.row.mine && root.width >= 480; opacity: root.row.head ? 1 : 0; name: root.row.sender_name; size: 34 }
            Rectangle {
                id: bubble
                objectName: "bubble-" + root.row.id
                readonly property real most: Math.min(560, column.width - 50 - (root.row.mine || root.width < 480 ? 0 : 40))
                width: Math.min(most, Math.max(inner.wanted + 24, 72))
                height: inner.implicitHeight + 16
                radius: 14
                color: root.row.mine ? Theme.accentSoft : Theme.panel
                border.width: root.lit ? 2 : root.row.mine ? 0 : 1
                border.color: root.lit ? Theme.accent : Theme.line

                Column {
                    id: inner
                    readonly property real room: bubble.most - 24
                    readonly property real wanted: Math.min(room, Math.max(who.visible ? who.implicitWidth : 0, quote.visible ? 220 : 0, body.visible ? body.wanted : 0,
                        files.visible ? 260 : 0, note.visible ? note.implicitWidth : 0, foot.implicitWidth))
                    x: 12
                    y: 8
                    width: bubble.width - 24
                    spacing: 5

                    Row {
                        id: who
                        visible: root.row.head && !root.row.mine
                        width: Math.min(implicitWidth, parent.width)
                        spacing: 6
                        Txt { id: sender; text: root.row.sender_name; px: 13.5; font.weight: Font.DemiBold; color: Theme.inkStrong; wrapMode: Text.NoWrap }
                        // The authenticated ID: the name beside it is only the server's word.
                        Txt { width: Math.min(implicitWidth, 120); anchors.baseline: sender.baseline; text: root.row.sender; px: 11; font.family: Theme.mono; color: Theme.muted; wrapMode: Text.NoWrap; elide: Text.ElideMiddle }
                    }
                    Press {
                        id: quote
                        visible: root.row.quote !== null && root.row.state !== "deleted"
                        width: parent.width
                        height: Math.max(44, quoted.implicitHeight + 10)
                        label: i18n("Show the thread")
                        corner: 6
                        onClicked: root.thread()
                        Rectangle { anchors.fill: parent; radius: 6; color: Theme.bg; opacity: quote.hovered ? 1 : 0.7 }
                        Rectangle { width: 3; height: parent.height; radius: 2; color: Theme.accent }
                        Column {
                            id: quoted
                            anchors { left: parent.left; right: parent.right; leftMargin: 11; rightMargin: 8; verticalCenter: parent.verticalCenter }
                            Txt { width: parent.width; text: root.row.quote?.name ?? ""; px: 12.5; font.weight: Font.DemiBold; color: Theme.accent; wrapMode: Text.NoWrap; elide: Text.ElideRight }
                            Txt { width: parent.width; text: root.row.quote?.text ?? ""; px: 13; wrapMode: Text.NoWrap; elide: Text.ElideRight }
                        }
                    }
                    TextEdit {
                        id: body
                        readonly property string plain: root.row.state === "deleted" ? i18n("Message deleted")
                            : root.row.state === "waiting" ? i18n("Waiting for the key to this message…")
                            : root.row.state === "failed" ? i18n("This message cannot be read here.") + " " + (root.row.reason ?? "") : root.row.body
                        readonly property bool links: root.readable && Format.hasLink(plain)
                        readonly property real wanted: measure.implicitWidth + 2
                        visible: plain !== ""
                        width: parent.width
                        textFormat: links ? TextEdit.RichText : TextEdit.PlainText
                        text: links ? Format.linked(plain, Theme.accent) : plain
                        color: root.readable ? Theme.inkStrong : Theme.muted
                        font.family: Theme.font
                        font.pixelSize: Math.round(15.5 * Theme.scale)
                        font.italic: !root.readable
                        wrapMode: TextEdit.Wrap
                        readOnly: true
                        selectByMouse: true
                        activeFocusOnPress: false
                        activeFocusOnTab: false
                        selectionColor: Theme.accent
                        selectedTextColor: Theme.onAccent
                        onLinkActivated: link => { if (/^https?:\/\//i.test(link)) Qt.openUrlExternally(link) }
                        Accessible.ignored: true
                        Text { id: measure; visible: false; textFormat: Text.PlainText; text: body.plain; font: body.font }
                    }
                    Column {
                        id: files
                        visible: (root.row.files?.length ?? 0) > 0
                        width: parent.width
                        spacing: 4
                        Repeater {
                            model: root.row.files ?? []
                            Press {
                                id: file
                                required property var modelData
                                required property int index
                                objectName: "file-" + modelData.name
                                width: files.width
                                height: 52
                                label: i18n("Save %1", modelData.name)
                                onClicked: root.save(index)
                                Rectangle { anchors.fill: parent; radius: 10; color: file.hovered ? Theme.panelHover : Theme.bg; border.width: 1; border.color: Theme.line }
                                Glyph { x: 12; anchors.verticalCenter: parent.verticalCenter; name: "file"; tint: Theme.accent }
                                Column {
                                    anchors { left: parent.left; right: arrow.left; leftMargin: 44; rightMargin: 8; verticalCenter: parent.verticalCenter }
                                    Txt { width: parent.width; text: file.modelData.name; px: 14; color: Theme.inkStrong; wrapMode: Text.NoWrap; elide: Text.ElideMiddle }
                                    Txt { text: Qt.locale().formattedDataSize(file.modelData.size); px: 12; color: Theme.muted }
                                }
                                Glyph { id: arrow; anchors { right: parent.right; rightMargin: 12; verticalCenter: parent.verticalCenter } name: "download" }
                            }
                        }
                    }
                    Txt {
                        id: note
                        visible: text !== ""
                        width: parent.width
                        px: 12
                        color: Theme.warning
                        text: [root.row.files_note ?? "", !root.readable || root.row.vouched ? ""
                               : root.row.restored ? i18n("Restored from your key backup: the sender's device could not be checked")
                               : i18n("Sent from a device its owner has not verified")].filter(t => t).join("\n")
                    }
                    Row {
                        id: foot
                        anchors.right: root.row.mine ? parent.right : undefined
                        spacing: 8
                        Txt { text: Format.time(root.row.created) + (root.row.edited ? " · " + i18n("edited") : ""); px: 11.5; color: Theme.muted }
                    }
                }
            }
            IconButton {
                objectName: "messageMenu"
                visible: root.row.state !== "deleted"
                anchors.verticalCenter: bubble.verticalCenter
                width: 44
                icon: "ellipsis-vertical"
                tint: Theme.muted
                label: i18n("Message actions")
                onClicked: root.menu()
            }
        }
        Flow {
            id: chips
            objectName: "chips"
            visible: (root.row.reactions?.length ?? 0) > 0 || root.row.replies > 0
            anchors.right: root.row.mine ? parent.right : undefined
            anchors.rightMargin: 50
            x: root.row.mine || root.width < 480 ? 0 : 40
            width: Math.min(bubble.most, implicitWidth)
            spacing: 6
            Repeater {
                model: root.row.reactions ?? []
                Press {
                    id: chip
                    required property var modelData
                    readonly property bool on: modelData.user_ids.indexOf(Core.state.account?.id ?? "") >= 0
                    objectName: "reaction-" + modelData.emoji
                    width: Math.max(52, emoji.implicitWidth + 22)
                    height: 44
                    corner: 12
                    role: Accessible.CheckBox
                    Accessible.checked: on
                    label: i18np("%2, %1 person", "%2, %1 people", modelData.user_ids.length, modelData.emoji)
                    onClicked: root.react(modelData.emoji, !on)
                    Rectangle { anchors { fill: parent; topMargin: 5; bottomMargin: 5 } radius: 12; color: chip.on ? Theme.accentSoft : Theme.panel; border.width: 1; border.color: chip.on ? Theme.accent : Theme.line }
                    Txt { id: emoji; anchors.centerIn: parent; text: chip.modelData.emoji + " " + chip.modelData.user_ids.length; px: 14; color: Theme.inkStrong }
                }
            }
            Press {
                visible: root.row.replies > 0
                width: answers.implicitWidth + 16
                height: 44
                label: answers.text
                onClicked: root.thread()
                Txt { id: answers; anchors.centerIn: parent; text: i18np("%1 reply", "%1 replies", root.row.replies); px: 13.5; font.weight: Font.Medium; color: Theme.accent }
            }
        }
    }
}
