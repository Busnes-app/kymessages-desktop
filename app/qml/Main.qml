import QtQuick
import QtQuick.Controls
import org.kde.kirigami as Kirigami

// The one window. Its width picks the layout: a bottom bar below 600px, a left rail from 600,
// and the chat list beside the open chat from 840.
Kirigami.ApplicationWindow {
    id: app
    width: 1100
    height: 760
    minimumWidth: 320
    minimumHeight: 300
    visible: true
    title: Core.brand.name
    color: Theme.bg
    pageStack.globalToolBar.style: Kirigami.ApplicationHeaderStyle.None

    readonly property bool rail: width >= 600
    readonly property bool split: width >= 840
    readonly property bool signedIn: !!Core.state.signed_in
    property string place: "chats"
    property string roomId
    property var room: null
    property bool verified: true // false once this device is known not to be
    property string ended
    readonly property bool chatting: room !== null && place !== "settings"
    // On a phone an open chat takes the whole window.
    readonly property bool covered: chatting && !rail

    function loadRooms() {
        if (signedIn) Core.call("rooms", {}, list => {
            if (!list) return
            roomModel.load(list)
            pick(list)
        })
    }
    function pick(list) { room = list.find(r => r.id === roomId) ?? null; if (!room) roomId = "" }
    function openRoom(id, done) {
        Core.call("rooms", {}, list => {
            if (!list) return
            roomId = id
            roomModel.load(list)
            pick(list)
            if (done) Qt.callLater(done)
        })
    }
    // Without an answer the composer stays: a check that failed says nothing about this device, and sending makes its own.
    function loadCrypto() { if (signedIn) Core.call("cryptoStatus", {}, status => verified = !["none", "moved", "unverified"].includes(status?.state)) }
    function showSearch() { place = "search"; search.item.focusField() }
    function say(text) { toast.text = text; toastTimer.restart() }
    function goBack() {
        if (chatting && !split) { roomId = ""; room = null }
        else if (place !== "chats") place = "chats"
    }
    function verifyDevice() { place = "settings"; Qt.callLater(settings.item.scrollToEncryption) }

    property bool settingsSeen: false // made on first use, then kept
    onPlaceChanged: if (place === "settings") settingsSeen = true

    onSignedInChanged: {
        settingsSeen = false
        place = "chats"
        roomId = ""
        room = null
        verified = true
        roomModel.load([])
        toastTimer.stop()
        toast.text = ""
        jump.stop()
        jump.target = ""
        if (signedIn) { ended = ""; loadRooms(); loadCrypto() }
    }
    onClosing: close => {
        // The process stays only when asked to, and a second launch brings the window back.
        if (Theme.background && signedIn) { close.accepted = false; app.hide() }
        else Qt.quit()
    }
    Component.onCompleted: Core.call("restore")

    Connections {
        target: Core
        function onEvent(name, data) {
            if (name === "rooms" || name === "messages") soon.restart()
            else if (name === "crypto") app.loadCrypto()
            else if (name === "error") app.say(data)
            else if (name === "ended") app.ended = data
        }
        function onUnreadChanged() { soon.restart() }
    }
    Timer { id: soon; interval: 60; onTriggered: app.loadRooms() }
    RowModel { id: roomModel }

    // An on-screen keyboard shortens the window. Scroll whatever holds the focused field so
    // that its cursor stays in sight.
    function reveal() {
        const line = activeFocusItem as TextInput
        const area = activeFocusItem as TextEdit
        const field = line ?? area
        if (!field) return
        const caret = line ? line.cursorRectangle : area.cursorRectangle
        for (let item = field.parent; item; item = item.parent) {
            const flick = item as Flickable
            if (!flick || flick.contentHeight <= flick.height) continue
            const spot = field.mapToItem(flick.contentItem, caret)
            if (spot.y + spot.height + 16 > flick.contentY + flick.height)
                flick.contentY = Math.min(spot.y + spot.height + 16 - flick.height, flick.contentHeight - flick.height)
            if (spot.y - 16 < flick.contentY) flick.contentY = Math.max(0, spot.y - 16)
        }
    }
    onHeightChanged: Qt.callLater(reveal)
    onActiveFocusItemChanged: Qt.callLater(reveal)

    Shortcut { sequences: [StandardKey.Back]; onActivated: app.goBack() }
    Shortcut { sequences: [StandardKey.Find]; enabled: app.signedIn; onActivated: app.showSearch() }
    Shortcut { sequences: [StandardKey.New]; enabled: app.signedIn; onActivated: newChat.item.open() }
    Shortcut { sequences: [StandardKey.Quit]; onActivated: Qt.quit() }

    Item {
        parent: app.contentItem
        anchors.fill: parent

        Loader {
            anchors.fill: parent
            active: !app.signedIn
            sourceComponent: SignIn { objectName: "signInPage"; notice: app.ended }
        }
        Item {
            anchors.fill: parent
            visible: app.signedIn

            // The demo always says what it is.
            Notice {
                id: strip
                objectName: "strip"
                width: parent.width
                height: visible ? implicitHeight : 0
                square: true
                property bool offline: false
                readonly property bool away: app.signedIn && !Core.state.demo && !Core.state.online
                onAwayChanged: if (!away) offline = false; else awayTimer.restart()
                Timer { id: awayTimer; interval: 4000; onTriggered: strip.offline = strip.away }
                visible: !!Core.state.demo || offline
                tone: offline ? "warning" : "info"
                icon: offline ? "wifi-off" : "message-circle"
                text: offline ? i18n("Offline. Showing what is on this device.") : i18n("Demo: sample chats. Nothing is sent or saved.")
                action: Core.state.demo ? i18n("Exit demo") : ""
                onActed: Core.call("signOut")
            }
            NavBar {
                id: nav
                rail: app.rail
                visible: !app.covered
                current: app.place
                onChosen: place => { if (place === "search") app.showSearch(); else app.place = place }
                x: 0
                y: rail ? strip.height : parent.height - height
                width: rail ? implicitWidth : parent.width
                height: rail ? parent.height - strip.height : implicitHeight
            }
            Item {
                id: body
                x: nav.rail ? nav.width : 0
                y: strip.height
                width: parent.width - x
                height: parent.height - y - (nav.rail || app.covered ? 0 : nav.height)

                Item {
                    id: side
                    visible: app.place !== "settings" && (app.split || !app.chatting)
                    width: app.split ? Math.round(Math.max(320, Math.min(420, body.width * 0.36))) : body.width
                    height: parent.height
                    Chats { id: chats; anchors.fill: parent; visible: app.place === "chats"; rooms: roomModel; current: app.roomId; onOpened: id => app.openRoom(id); onAdd: newChat.item.open() }
                    // Like every page that remembers something, made anew for each account.
                    Loader {
                        id: search
                        anchors.fill: parent
                        active: app.signedIn
                        visible: app.place === "search"
                        sourceComponent: SearchPane {
                            objectName: "searchPane"
                            onFailed: text => app.say(text)
                            onOpened: (room, message) => app.openRoom(room, () => jump.begin(message))
                        }
                    }
                    Rectangle { visible: app.split; anchors.right: parent.right; width: 1; height: parent.height; color: Theme.line }
                }
                Loader {
                    id: conversation
                    visible: app.chatting
                    active: app.room !== null
                    x: app.split ? side.width : 0
                    width: body.width - x
                    height: parent.height
                    sourceComponent: Conversation {
                        objectName: "conversation"
                        room: app.room
                        back: !app.split
                        verified: app.verified
                        onClosed: app.goBack()
                        onVerifyDevice: app.verifyDevice()
                        onFailed: text => app.say(text)
                    }
                }
                Column {
                    visible: app.split && !app.chatting && app.place !== "settings"
                    x: side.width + (body.width - side.width - width) / 2
                    y: (body.height - height) / 2
                    width: 280
                    spacing: 12
                    Glyph { anchors.horizontalCenter: parent.horizontalCenter; name: "messages-square"; size: 40; tint: Theme.muted }
                    Txt { width: parent.width; horizontalAlignment: Text.AlignHCenter; px: 15; text: i18n("Choose a chat to read it here.") }
                }
                Loader {
                    id: settings
                    anchors.fill: parent
                    active: app.signedIn && app.settingsSeen
                    visible: app.place === "settings"
                    sourceComponent: Settings { objectName: "settings"; onFailed: text => app.say(text) }
                }
            }
        }
        // Messages load after the chat opens; try until the one looked for is there.
        Timer {
            id: jump
            property string target
            property int left
            interval: 100
            repeat: true
            function begin(id) { target = id; left = 20; running = true }
            onTriggered: if (--left <= 0 || conversation.item?.jump(target)) running = false
        }
        Rectangle {
            id: toast
            property alias text: toastText.text
            objectName: "toast"
            anchors { horizontalCenter: parent.horizontalCenter; bottom: parent.bottom; bottomMargin: 84 }
            width: Math.min(parent.width - 32, toastText.implicitWidth + 32)
            height: toastText.implicitHeight + 22
            radius: 10
            color: Theme.inkStrong
            visible: toastTimer.running
            z: 10
            Accessible.role: Accessible.AlertMessage
            Accessible.name: text
            Txt { id: toastText; anchors.centerIn: parent; width: Math.min(implicitWidth, app.width - 64); horizontalAlignment: Text.AlignHCenter; color: Theme.bg }
            TapHandler { onTapped: toastTimer.stop() }
        }
        Timer { id: toastTimer; interval: 5000 }
        Loader {
            id: newChat
            active: app.signedIn
            sourceComponent: Item {
                function open() { sheet.open() }
                NewChat { id: sheet; onMade: id => { app.place = "chats"; app.openRoom(id) } }
            }
        }
    }
}
