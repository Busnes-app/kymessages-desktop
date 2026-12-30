import QtQuick

// The safety number of each other person in a chat, to compare and mark as verified.
Sheet {
    id: root
    objectName: "verifySheet"
    title: i18n("Verify keys")
    property string room
    property var people: null
    property string error
    property int asked: 0

    function show(id) {
        room = id
        load()
        open()
    }
    function load() {
        const n = ++asked
        people = null // an earlier answer says nothing now
        error = ""
        Core.call("contacts", { room: room }, (found, failure) => {
            if (n !== asked) return
            people = found ?? []
            error = failure ? failure.message : ""
        })
    }

    Txt { width: parent.width; visible: root.people === null; text: i18n("Checking keys…") }
    Notice { width: parent.width; visible: root.error !== ""; tone: "danger"; text: root.error }
    Txt { width: parent.width; visible: root.people?.length === 0 && root.error === ""; text: i18n("Nobody else is in this chat.") }
    Repeater {
        model: root.people ?? []
        Rectangle {
            id: card
            required property var modelData
            readonly property var key: modelData.key
            width: parent.width
            height: body.implicitHeight + 28
            radius: 14
            color: Theme.panel
            border.width: 1
            border.color: Theme.line
            Column {
                id: body
                x: 14
                y: 14
                width: parent.width - 28
                spacing: 10
                Row {
                    width: parent.width
                    spacing: 10
                    Avatar { name: card.modelData.name; size: 36 }
                    Column {
                        width: parent.width - 46
                        Txt { width: parent.width; text: card.modelData.name; px: 15.5; font.weight: Font.DemiBold; color: Theme.inkStrong; elide: Text.ElideRight; wrapMode: Text.NoWrap }
                        Txt { width: parent.width; text: card.modelData.id; px: 11.5; font.family: Theme.mono; color: Theme.muted; elide: Text.ElideMiddle; wrapMode: Text.NoWrap }
                    }
                }
                Txt { width: parent.width; visible: !card.key; text: i18n("No key to compare yet. %1 needs encryption set up, and this device must be verified.", card.modelData.name) }
                Txt {
                    objectName: "safetyNumber"
                    width: parent.width
                    visible: !!card.key
                    text: card.key?.safety_number ?? ""
                    font.family: Theme.mono
                    font.wordSpacing: 4
                    px: 16
                    lineHeight: 1.3
                    color: Theme.inkStrong
                    Accessible.name: i18n("Safety number") + " " + text
                }
                Row {
                    visible: !!card.key
                    width: parent.width
                    spacing: 8
                    Glyph { id: mark; size: 20; name: card.key?.verified ? "shield-check" : "shield-alert"; tint: card.key?.verified ? Theme.success : Theme.warning }
                    Txt { width: parent.width - 28; objectName: "keyVerdict"; text: !card.key?.checked ? i18n("%1's key could not be checked right now. Try again later.", card.modelData.name) : card.key.verified ? i18n("You verified %1's key.", card.modelData.name) : i18n("Not verified. Compare this number with %1 in person or on a call you trust.", card.modelData.name) }
                }
                Btn {
                    objectName: "markVerified"
                    visible: !!card.key?.checked
                    width: parent.width
                    kind: card.key?.verified ? "plain" : "primary"
                    text: card.key?.verified ? i18n("Mark as not verified") : i18n("Mark as verified")
                    onClicked: Core.call("markVerified", { user: card.modelData.id, key: card.key.fingerprint, on: !card.key.verified }, (_, failure) => failure ? root.error = failure.message : root.load())
                }
            }
        }
    }
}
