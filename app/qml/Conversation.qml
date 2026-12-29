import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import org.kde.kirigami as Kirigami
import "format.js" as Format

// One chat: its messages, or one thread of them, and the composer.
Item {
    id: root
    required property var room // a row of the room list
    property bool back: false
    property bool verified: true
    signal closed
    signal verifyDevice
    signal failed(string text)

    property var messages: []
    property bool more: false
    property real synced: 0
    property real marked: 0 // the newest message this page told the server was read
    property bool loadingOlder: false
    property string threadId
    property string litId
    property var replyTo: null
    property var editing: null
    property var conflict: null // the message being edited reads something else by now (a "changed" failure)
    onEditingChanged: conflict = null
    property var files: [] // paths to send
    property bool sending: false
    property var drafts: ({})
    // Enter sends where there is a real keyboard, and makes a line on a phone's.
    readonly property bool enterSends: !Kirigami.Settings.isMobile && !Kirigami.Settings.tabletMode

    function load() {
        const id = room.id
        Core.call("messages", { room: id }, (page, failure) => {
            if (id !== root.room.id) return
            if (failure) return root.failed(failure.message)
            const newest = page.messages.length ? page.messages[page.messages.length - 1] : null
            // Only who reads the newest message is taken to the next; send() goes there itself.
            const follow = !newest || !messages.length || list.atYEnd
            messages = page.messages
            more = page.more
            synced = page.synced
            if (!follow) list.hold()
            show()
            if (follow) list.toNewest()
            markRead()
        })
    }
    function text(message) {
        return message.state === "read" ? message.body.replace(/\s+/g, " ") || i18np("%1 file", "%1 files", message.files?.length ?? 0)
            : message.state === "deleted" ? i18n("Message deleted") : i18n("A message this device cannot read")
    }
    function show() {
        const me = Core.state.account.id
        const byId = new Map(messages.map(m => [m.id, m]))
        const replies = new Map()
        for (const m of messages) if (m.reply_to && m.state !== "deleted") replies.set(m.reply_to, (replies.get(m.reply_to) ?? 0) + 1)
        let before = null
        const rows = (threadId ? Format.thread(messages, threadId) : messages).map(m => {
            const day = !before || !Format.sameDay(before.created, m.created)
            const to = byId.get(m.reply_to)
            const row = Object.assign({}, m, {
                mine: m.sender === me,
                day: !day ? "" : Format.sameDay(m.created, Date.now()) ? i18n("Today") : Qt.formatDate(new Date(m.created), Qt.locale().dateFormat(0)),
                head: day || before.sender !== m.sender || m.created - before.created > 300000,
                quote: m.reply_to && !threadId ? { name: to ? (to.sender === me ? i18n("You") : to.sender_name) : i18n("Reply"), text: to ? text(to) : i18n("An earlier message") } : null,
                replies: threadId ? 0 : replies.get(m.id) ?? 0
            })
            before = m
            return row
        })
        rowModel.load(rows.reverse()) // newest first: the view grows upwards
    }
    // Tells the server the messages were read, only while they are on screen.
    function markRead() {
        if (synced <= Math.max(room.last_read_seq, marked) || !Window.active || !list.atYEnd || threadId || !visible) return
        const id = room.id
        marked = synced
        Core.call("read", { room: id, seq: synced }, (_, failure) => { if (failure && id === room.id) marked = 0 })
    }
    function jump(id) {
        const at = rowModel.find(id)
        if (at < 0) return false
        list.newest = false
        list.held = null
        list.positionViewAtIndex(at, ListView.Center)
        litId = id
        unlight.restart()
        return true
    }
    function older() {
        if (loadingOlder) return
        loadingOlder = true
        Core.call("older", { room: room.id }, (_, failure) => {
            loadingOlder = false
            if (failure) root.failed(failure.message)
            else load()
        })
    }
    function send() {
        const body = composer.text.trim()
        if (sending || (!body && !files.length)) return
        const id = room.id
        const done = (_, failure) => {
            sending = false
            if (failure) {
                if (failure.code === "verify") root.verifyDevice()
                if (failure.code === "changed" && editing) { conflict = failure; return load() }
                return root.failed(failure.message)
            }
            if (id !== root.room.id) { delete drafts[id]; return }
            reset()
            load()
            list.toNewest()
        }
        sending = true
        if (editing) Core.call("edit", { room: id, message: editing.id, text: body, edited: conflict?.edited ?? (conflict ? 0 : editing.edited ?? 0) }, done)
        else Core.call("send", { room: id, text: body, reply_to: replyTo?.id ?? threadId, files: files }, done)
    }
    function reset() {
        replyTo = null
        editing = null
        files = []
        composer.text = ""
    }
    function openThread(id) {
        threadId = Format.rootOf(messages, id)
        show()
        list.toNewest()
    }
    function closeThread() {
        threadId = ""
        replyTo = null
        show()
        list.toNewest()
    }
    function attach(urls) {
        const paths = files.concat(urls.map(url => Core.localFile(url)).filter(path => path && !files.includes(path)))
        if (paths.length > 10) root.failed(i18n("A message takes up to 10 files."))
        files = paths.slice(0, 10)
    }
    function act(what, message) {
        actions.close()
        if (what === "reply") { replyTo = message; editing = null; composer.forceActiveFocus() }
        else if (what === "thread") openThread(message.id)
        else if (what === "copy") Core.copy(message.body)
        else if (what === "edit") { reset(); editing = message; composer.text = message.body; composer.forceActiveFocus(); composer.cursorPosition = composer.length }
        else if (what === "delete") confirmDelete.open()
    }
    function react(message, emoji, on) {
        actions.close()
        Core.call("react", { room: room.id, message: message.id, emoji: emoji, on: on }, (_, failure) => failure ? root.failed(failure.message) : load())
    }

    property string shownRoom
    function enter() {
        if (shownRoom === room.id) return
        if (shownRoom) drafts[shownRoom] = editing ? "" : composer.text
        shownRoom = room.id
        messages = []
        synced = marked = 0
        rowModel.load([])
        threadId = ""
        reset()
        composer.text = drafts[room.id] ?? ""
        Core.call("open", { room: room.id })
        load()
    }
    onRoomChanged: enter()
    Component.onCompleted: enter()
    Component.onDestruction: Core.call("open", { room: "" }, () => {})
    Connections {
        target: Core
        function onEvent(name, data) { if (name === "messages" && data.room === root.room.id) root.load(); else if (name === "crypto") root.load() }
    }
    Connections { target: root.Window.window; function onActiveChanged() { root.markRead() } }
    Timer { id: unlight; interval: 2500; onTriggered: root.litId = "" }
    RowModel { id: rowModel }

    Rectangle { anchors.fill: parent; color: Theme.bg }
    Item {
        id: head
        width: parent.width
        height: 60
        IconButton {
            id: backButton
            objectName: "back"
            x: 4
            anchors.verticalCenter: parent.verticalCenter
            visible: root.back || root.threadId !== ""
            icon: "arrow-left"
            label: i18n("Back")
            onClicked: root.threadId ? root.closeThread() : root.closed()
        }
        Avatar {
            id: face
            anchors { left: backButton.visible ? backButton.right : parent.left; leftMargin: backButton.visible ? 4 : 16; verticalCenter: parent.verticalCenter }
            size: 36
            name: root.room.name
            icon: root.threadId ? "reply" : root.room.kind === "dm" ? "" : root.room.is_private ? "lock" : "hash"
        }
        Column {
            anchors { left: face.right; right: keys.left; leftMargin: 10; rightMargin: 4; verticalCenter: parent.verticalCenter }
            Txt { objectName: "roomTitle"; width: parent.width; text: root.threadId ? i18n("Thread") : root.room.name; px: 17; font.weight: Font.DemiBold; color: Theme.inkStrong; wrapMode: Text.NoWrap; elide: Text.ElideRight; Accessible.role: Accessible.Heading }
            Txt { width: parent.width; visible: text !== ""; text: root.threadId ? root.room.name : root.room.topic; px: 12.5; color: Theme.muted; wrapMode: Text.NoWrap; elide: Text.ElideRight }
        }
        IconButton { id: keys; objectName: "verifyKeys"; anchors { right: parent.right; rightMargin: 8; verticalCenter: parent.verticalCenter } icon: "shield-check"; label: i18n("Verify keys"); onClicked: verify.show(root.room.id) }
        Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: Theme.line }
    }

    ListView {
        id: list
        objectName: "messageList"
        anchors { left: parent.left; right: parent.right; top: head.bottom; bottom: composerBox.top }
        verticalLayoutDirection: ListView.BottomToTop
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        cacheBuffer: 800
        model: rowModel
        header: Item { height: 10 }
        footer: Item {
            width: list.width
            height: older.visible ? 72 : 10
            Btn { id: older; objectName: "older"; anchors.centerIn: parent; visible: root.more && !root.threadId; kind: "plain"; text: root.loadingOlder ? i18n("Loading…") : i18n("Load older messages"); busy: root.loadingOlder; onClicked: root.older() }
        }
        ScrollBar.vertical: Bar { id: bar; onPressedChanged: { list.held = null; if (!pressed) list.newest = list.atYEnd } }
        // The list grows upwards, so its end is the newest message.
        // Stay on the newest message when the keyboard or the composer takes some of the height.
        property bool newest: true
        onMovementEnded: newest = atYEnd
        onHeightChanged: if (newest) toNewest()
        // Everyone else keeps their place, where the list alone would push it up for a new message.
        // A new bubble gets its height a moment later, so the place is held for a moment too.
        property Item held: null
        property real place
        function hold() {
            release.restart()
            if (held || bar.pressed) return // the first place counts, not where a half-drawn bubble pushed it
            held = itemAt(0, contentY + height / 2)
            place = held ? held.y - contentY : 0
        }
        function toNewest() { held = null; positionViewAtBeginning() }
        function keep() { if (held && !moving && Math.abs(held.y - place - contentY) > 0.5) contentY = held.y - place }
        onMovementStarted: held = null
        Connections { target: list.held; function onYChanged() { Qt.callLater(list.keep) } }
        Timer { id: release; interval: 500; onTriggered: list.held = null }
        // Halfway through a resize it can seem to be at the end, so look when that is done.
        onAtYEndChanged: Qt.callLater(arrived)
        function arrived() { if (atYEnd) { newest = true; root.markRead() } }
        delegate: Bubble {
            width: list.width
            lit: row.id === root.litId
            onMenu: actions.show(row)
            onThread: root.openThread(row.id)
            onReact: (emoji, on) => root.react(row, emoji, on)
            onSave: index => saveDialog.ask(row, index)
        }
        Txt {
            anchors.centerIn: parent
            width: parent.width - 48
            horizontalAlignment: Text.AlignHCenter
            visible: rowModel.count === 0
            text: i18n("No messages here yet. Only the people in this chat can read what you write.")
        }
    }

    Rectangle {
        id: composerBox
        anchors { left: parent.left; right: parent.right; bottom: parent.bottom }
        height: stack.implicitHeight + 16
        color: Theme.bg
        Rectangle { width: parent.width; height: 1; color: Theme.line }
        Column {
            id: stack
            x: 8
            y: 8
            width: parent.width - 16
            spacing: 8

            Notice {
                width: parent.width
                visible: !root.verified
                tone: "warning"
                text: i18n("Verify this device to read and send encrypted messages.")
                action: i18n("Verify")
                onActed: root.verifyDevice()
            }
            Txt { width: parent.width; visible: root.verified && root.room.closed_at > 0; horizontalAlignment: Text.AlignHCenter; padding: 10; text: i18n("This chat is closed.") }
            Notice {
                objectName: "editConflict"
                width: parent.width
                visible: root.conflict !== null
                tone: "warning"
                text: root.conflict === null ? "" : root.conflict.now === undefined
                    ? root.conflict.message + "\n" + i18n("Save again to replace it with your text, or cancel.")
                    : i18n("This message was changed in the meantime. It now reads:") + "\n" + root.conflict.now + "\n" + i18n("Save again to replace it with your text, or cancel.")
            }
            Row {
                visible: root.replyTo !== null || root.editing !== null
                width: parent.width
                Glyph { width: 36; anchors.verticalCenter: parent.verticalCenter; name: root.editing ? "pencil" : "reply"; size: 18; tint: Theme.accent }
                Column {
                    width: parent.width - 80
                    anchors.verticalCenter: parent.verticalCenter
                    Txt { width: parent.width; px: 12.5; color: Theme.accent; font.weight: Font.DemiBold; wrapMode: Text.NoWrap; elide: Text.ElideRight; text: root.editing ? i18n("Editing your message") : i18n("Replying to %1", root.replyTo?.mine ? i18n("yourself") : root.replyTo?.sender_name ?? "") }
                    Txt { width: parent.width; px: 13; wrapMode: Text.NoWrap; elide: Text.ElideRight; text: root.replyTo ? root.text(root.replyTo) : root.editing ? root.text(root.editing) : "" }
                }
                IconButton { icon: "x"; label: i18n("Cancel"); onClicked: { if (root.editing) composer.text = ""; root.replyTo = null; root.editing = null } }
            }
            Flow {
                visible: root.files.length > 0
                width: parent.width
                spacing: 6
                Repeater {
                    model: root.files
                    Rectangle {
                        id: chip
                        required property string modelData
                        width: Math.min(260, stack.width)
                        height: 44
                        radius: 10
                        color: Theme.panel
                        border.width: 1
                        border.color: Theme.line
                        Txt { anchors { left: parent.left; right: drop.left; leftMargin: 12; verticalCenter: parent.verticalCenter } text: chip.modelData.split("/").pop(); px: 13.5; wrapMode: Text.NoWrap; elide: Text.ElideMiddle }
                        IconButton { id: drop; anchors.right: parent.right; icon: "x"; label: i18n("Remove %1", chip.modelData.split("/").pop()); onClicked: root.files = root.files.filter(f => f !== chip.modelData) }
                    }
                }
            }
            Row {
                visible: root.verified && !root.room.closed_at
                width: parent.width
                spacing: 4
                IconButton { id: clip; objectName: "attach"; anchors.bottom: parent.bottom; visible: !root.editing; icon: "paperclip"; label: i18n("Attach encrypted files"); enabled: !root.sending; onClicked: openDialog.open() }
                ScrollView {
                    width: parent.width - 48 - (clip.visible ? 48 : 0)
                    height: Math.min(Math.max(44, composer.implicitHeight), Math.max(44, Math.min(160, root.height * 0.35)))
                    TextArea {
                        id: composer
                        objectName: "composer"
                        placeholderText: root.sending ? i18n("Sending…") : i18n("Encrypted message")
                        placeholderTextColor: Theme.muted
                        wrapMode: TextArea.Wrap
                        textFormat: TextEdit.PlainText
                        color: Theme.inkStrong
                        selectionColor: Theme.accent
                        selectedTextColor: Theme.onAccent
                        font.family: Theme.font
                        font.pixelSize: Math.round(16 * Theme.scale)
                        leftPadding: 14
                        rightPadding: 14
                        topPadding: 11
                        bottomPadding: 11
                        readOnly: root.sending
                        KeyNavigation.priority: KeyNavigation.BeforeItem
                        KeyNavigation.tab: sendButton
                        Accessible.name: i18n("Message")
                        background: Rectangle { radius: 14; color: Theme.panel; border.width: composer.activeFocus ? 2 : 1; border.color: composer.activeFocus ? Theme.accent : Theme.fieldLine }
                        Keys.onPressed: event => {
                            const enter = event.key === Qt.Key_Return || event.key === Qt.Key_Enter
                            if (enter && ((root.enterSends && !(event.modifiers & Qt.ShiftModifier)) || (event.modifiers & Qt.ControlModifier))) {
                                event.accepted = true
                                root.send()
                            } else if (event.key === Qt.Key_Escape && (root.replyTo || root.editing)) {
                                event.accepted = true
                                if (root.editing) composer.text = ""
                                root.replyTo = root.editing = null
                            }
                        }
                    }
                }
                IconButton {
                    id: sendButton
                    objectName: "send"
                    anchors.bottom: parent.bottom
                    icon: root.editing ? "check" : "send"
                    filled: true
                    label: root.editing ? i18n("Save") : i18n("Send")
                    enabled: !root.sending && (composer.text.trim() !== "" || root.files.length > 0)
                    onClicked: root.send()
                }
            }
        }
    }
    DropArea {
        anchors.fill: parent
        enabled: root.verified && !root.room.closed_at && !root.editing
        onDropped: drop => { if (drop.hasUrls) root.attach(drop.urls) }
    }

    FileDialog { id: openDialog; title: i18n("Attach encrypted files"); fileMode: FileDialog.OpenFiles; onAccepted: root.attach(selectedFiles) }
    FileDialog {
        id: saveDialog
        property var message
        property int index
        title: i18n("Save file")
        fileMode: FileDialog.SaveFile
        function ask(row, at) {
            message = row
            index = at
            // The name is the sender's: only its last part may suggest where to save.
            const name = row.files[at].name.replace(/[\/\\\x00-\x1f]/g, "_").replace(/^\.+/, "") || "file"
            selectedFile = currentFolder + "/" + encodeURIComponent(name)
            open()
        }
        onAccepted: Core.call("saveFile", { room: root.room.id, message: message.id, index: index, path: Core.localFile(selectedFile) },
                              (saved, failure) => root.failed(failure ? failure.message : i18n("Saved %1", saved.name)))
    }
    VerifyKeys { id: verify }

    Sheet {
        id: actions
        objectName: "messageActions"
        property var message: null
        title: i18n("Message")
        function show(row) { message = row; open() }
        component Act: Press {
            id: act
            property string icon
            property color tint: Theme.inkStrong
            width: parent.width
            height: 48
            Rectangle { anchors.fill: parent; radius: 10; color: act.hovered ? Theme.panelHover : "transparent" }
            Row {
                x: 10
                anchors.verticalCenter: parent.verticalCenter
                spacing: 14
                Glyph { name: act.icon; tint: act.tint }
                Txt { anchors.verticalCenter: parent.verticalCenter; text: act.label; px: 15.5; color: act.tint }
            }
        }
        Row {
            visible: actions.message?.state === "read"
            spacing: 6
            Repeater {
                model: ["👍", "❤️", "🎉", "👀"] // the web app's quick reactions
                Press {
                    id: quick
                    required property string modelData
                    readonly property bool on: (actions.message?.reactions ?? []).some(r => r.emoji === modelData && r.user_ids.includes(Core.state.account?.id))
                    objectName: "quick-" + modelData
                    width: 52
                    height: 48
                    label: on ? i18n("Remove reaction %1", modelData) : i18n("React with %1", modelData)
                    onClicked: root.react(actions.message, modelData, !on)
                    Rectangle { anchors.fill: parent; radius: 10; color: quick.on ? Theme.accentSoft : quick.hovered ? Theme.panelHover : Theme.panel; border.width: 1; border.color: quick.on ? Theme.accent : Theme.line }
                    Txt { anchors.centerIn: parent; text: quick.modelData; px: 21 }
                }
            }
        }
        Column {
            width: parent.width
            Act { objectName: "actReply"; icon: "reply"; label: i18n("Reply"); visible: actions.message?.state === "read" && root.verified; onClicked: root.act("reply", actions.message) }
            Act { objectName: "actThread"; icon: "messages-square"; label: i18n("Show thread"); visible: !root.threadId && (!!actions.message?.reply_to || actions.message?.replies > 0); onClicked: root.act("thread", actions.message) }
            Act { objectName: "actCopy"; icon: "copy"; label: i18n("Copy text"); visible: actions.message?.state === "read" && actions.message.body !== ""; onClicked: root.act("copy", actions.message) }
            Act { objectName: "actEdit"; icon: "pencil"; label: i18n("Edit"); visible: !!actions.message?.mine && !!actions.message.provenance && root.verified; onClicked: root.act("edit", actions.message) }
            Act { objectName: "actDelete"; icon: "trash-2"; tint: Theme.danger; label: i18n("Delete"); visible: !!actions.message?.mine; onClicked: root.act("delete", actions.message) }
        }
        Txt { width: parent.width; px: 12; color: Theme.muted; text: i18n("Reactions are not end-to-end encrypted: the server can see them.") }
    }
    Sheet {
        id: confirmDelete
        title: i18n("Delete message?")
        Txt { width: parent.width; px: 15; text: i18n("It is deleted for everyone in this chat. This cannot be undone.") }
        Btn {
            objectName: "confirmDelete"
            width: parent.width
            kind: "danger"
            text: i18n("Delete")
            onClicked: {
                confirmDelete.close()
                Core.call("delete", { room: root.room.id, message: actions.message.id }, (_, failure) => failure ? root.failed(failure.message) : root.load())
            }
        }
    }
}
