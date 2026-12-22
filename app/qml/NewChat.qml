import QtQuick
import QtQuick.Controls

// Starting a direct message or a channel.
Sheet {
    id: root
    objectName: "newChatSheet"
    title: i18n("New chat")
    property var people: null
    property var chosen: []
    property bool channel: false
    property bool busy: false
    property string error
    signal made(string room)

    onAboutToShow: {
        people = null
        chosen = []
        channel = false
        error = ""
        filter.text = name.text = topic.text = ""
        Core.call("users", {}, (found, failure) => {
            people = found ?? []
            error = failure ? failure.message : ""
        })
    }
    function finish(room, failure) {
        busy = false
        if (failure) return error = failure.message
        close()
        made(room.id)
    }

    component Tab: Press {
        id: tab
        property bool on
        role: Accessible.RadioButton
        Accessible.checked: on
        height: 44
        Rectangle { anchors.fill: parent; radius: 10; color: tab.on ? Theme.accentSoft : Theme.panel; border.width: 1; border.color: tab.on ? Theme.accent : Theme.line }
        Txt { anchors.centerIn: parent; width: Math.min(implicitWidth, parent.width - 12); text: tab.label; px: 14.5; color: Theme.inkStrong; font.weight: tab.on ? Font.DemiBold : Font.Normal; wrapMode: Text.NoWrap; elide: Text.ElideRight }
    }
    Row {
        width: parent.width
        spacing: 8
        Tab { width: (parent.width - 8) / 2; label: i18n("Direct message"); on: !root.channel; onClicked: root.channel = false }
        Tab { objectName: "tabChannel"; width: (parent.width - 8) / 2; label: i18n("Channel"); on: root.channel; onClicked: root.channel = true }
    }
    Notice { width: parent.width; visible: root.error !== ""; tone: "danger"; text: root.error }
    Field { id: name; objectName: "channelName"; visible: root.channel; width: parent.width; label: i18n("Channel name") }
    Field { id: topic; visible: root.channel; width: parent.width; label: i18n("Topic (optional)") }
    Press {
        id: hidden
        property bool on: true
        visible: root.channel
        width: parent.width
        height: Math.max(48, privacy.implicitHeight + 8)
        role: Accessible.CheckBox
        Accessible.checked: on
        label: i18n("Private channel")
        onClicked: on = !on
        Rectangle { id: box; anchors.verticalCenter: parent.verticalCenter; width: 24; height: 24; radius: 6; color: hidden.on ? Theme.accent : Theme.panel; border.width: hidden.on ? 0 : 1; border.color: Theme.fieldLine
            Glyph { anchors.centerIn: parent; visible: hidden.on; name: "check"; size: 18; tint: Theme.onAccent } }
        Column {
            id: privacy
            anchors { left: box.right; right: parent.right; leftMargin: 12; verticalCenter: parent.verticalCenter }
            Txt { width: parent.width; text: hidden.label; px: 15; color: Theme.inkStrong }
            Txt { width: parent.width; px: 12.5; color: Theme.muted; text: hidden.on ? i18n("Only people you add can find it.") : i18n("Anyone on this server can find and join it.") }
        }
    }
    Txt { visible: root.channel; text: i18n("People"); px: 13 }
    Field { id: filter; width: parent.width; placeholder: i18n("Find people") }
    Txt { width: parent.width; visible: root.people === null; text: i18n("Loading people…") }
    Txt { width: parent.width; visible: root.people?.length === 0 && root.error === ""; text: i18n("There is nobody else on this server yet.") }
    Column {
        width: parent.width
        Repeater {
            model: (root.people ?? []).filter(p => (p.display_name + " " + p.username).toLowerCase().includes(filter.text.trim().toLowerCase())).slice(0, 100)
            Press {
                id: person
                required property var modelData
                readonly property bool on: root.chosen.includes(modelData.id)
                objectName: "person-" + modelData.username
                width: parent.width
                height: 56
                role: root.channel ? Accessible.CheckBox : Accessible.Button
                Accessible.checked: on
                label: modelData.display_name || modelData.username
                enabled: !root.busy
                onClicked: {
                    if (root.channel) {
                        root.chosen = on ? root.chosen.filter(id => id !== modelData.id) : root.chosen.concat(modelData.id)
                    } else {
                        root.busy = true
                        Core.call("openDM", { user: modelData.id }, root.finish)
                    }
                }
                Rectangle { anchors.fill: parent; radius: 10; color: person.hovered ? Theme.panelHover : "transparent" }
                Avatar { id: face; x: 8; anchors.verticalCenter: parent.verticalCenter; name: person.label; size: 38 }
                Column {
                    anchors { left: face.right; right: tick.left; leftMargin: 12; rightMargin: 8; verticalCenter: parent.verticalCenter }
                    Txt { width: parent.width; text: person.label; px: 15; color: Theme.inkStrong; wrapMode: Text.NoWrap; elide: Text.ElideRight }
                    Txt { width: parent.width; text: "@" + person.modelData.username; px: 12.5; color: Theme.muted; wrapMode: Text.NoWrap; elide: Text.ElideRight }
                }
                Glyph { id: tick; anchors { right: parent.right; rightMargin: 12; verticalCenter: parent.verticalCenter } name: root.channel ? "check" : "chevron-right"; tint: Theme.accent; opacity: root.channel && !person.on ? 0 : 1 }
            }
        }
    }
    Btn {
        objectName: "createChannel"
        visible: root.channel
        width: parent.width
        text: i18n("Create channel")
        busy: root.busy
        enabled: !busy && name.text.trim() !== ""
        onClicked: {
            root.busy = true
            root.error = ""
            Core.call("createChannel", { name: name.text.trim(), topic: topic.text.trim(), private: hidden.on, members: root.chosen }, root.finish)
        }
    }
}
