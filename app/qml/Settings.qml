import QtQuick
import QtQuick.Controls

// Account, encryption, appearance and the app itself.
Item {
    id: root
    signal failed(string text)
    readonly property var account: Core.state.account ?? ({})
    readonly property bool demo: !!Core.state.demo

    component Card: Rectangle {
        default property alias content: inner.data
        property string title
        width: parent.width
        height: inner.implicitHeight + 32
        radius: 14
        color: Theme.panel
        border.width: 1
        border.color: Theme.line
        Column {
            id: inner
            x: 16
            y: 16
            width: parent.width - 32
            spacing: 12
            Txt { text: parent.parent.title; px: 17; font.weight: Font.DemiBold; color: Theme.inkStrong; Accessible.role: Accessible.Heading }
        }
    }
    component Fact: Column {
        property string name
        property string value
        property bool mono: false
        width: parent.width
        visible: value !== ""
        spacing: 1
        Txt { text: parent.name; px: 12.5; color: Theme.muted }
        Txt { width: parent.width; text: parent.value; px: 15; color: Theme.inkStrong; font.family: parent.mono ? Theme.mono : Theme.font; wrapMode: Text.WrapAtWordBoundaryOrAnywhere }
    }

    function scrollToEncryption() { flick.contentY = Math.min(encryption.y, Math.max(0, flick.contentHeight - flick.height)) }

    Flickable {
        id: flick
        objectName: "settingsFlick"
        anchors.fill: parent
        contentHeight: page.implicitHeight + 40
        boundsBehavior: Flickable.StopAtBounds
        clip: true
        ScrollBar.vertical: Bar {}
        Column {
            id: page
            width: Math.min(640, parent.width - 32)
            x: (parent.width - width) / 2
            y: 14
            spacing: 16

            Txt { text: i18n("Settings"); px: 22; font.weight: Font.Bold; color: Theme.inkStrong; Accessible.role: Accessible.Heading }

            Card {
                title: i18n("Account")
                Row {
                    width: parent.width
                    spacing: 12
                    Avatar { name: root.account.display_name ?? ""; size: 48 }
                    Column {
                        width: parent.width - 60
                        anchors.verticalCenter: parent.verticalCenter
                        Txt { width: parent.width; text: root.account.display_name ?? ""; px: 17; font.weight: Font.DemiBold; color: Theme.inkStrong; elide: Text.ElideRight; wrapMode: Text.NoWrap }
                        Txt { width: parent.width; text: root.demo ? i18n("Demo, not a real account") : "@" + (root.account.username ?? ""); px: 13.5; elide: Text.ElideRight; wrapMode: Text.NoWrap }
                    }
                }
                Fact { name: i18n("Server"); value: root.demo ? i18n("None: sample chats on this device") : Core.state.server ?? ""; mono: !root.demo }
                Fact { visible: !root.demo; name: i18n("Connection"); value: Core.state.online ? i18n("Connected") : i18n("Offline. The app keeps trying.") }
                Fact { visible: !root.demo; name: i18n("User ID"); value: root.account.id ?? ""; mono: true }
                Notice { width: parent.width; visible: Core.state.memory_only && !root.demo; tone: "warning"; text: i18n("This desktop has no password store, so nothing is saved. You will need to sign in again after you close the app.") }
                Btn { objectName: "signOut"; width: parent.width; kind: root.demo ? "primary" : "danger"; icon: "log-out"; text: root.demo ? i18n("Exit demo") : i18n("Sign out"); onClicked: root.demo ? Core.call("signOut") : confirmSignOut.open() }
            }
            Card {
                id: encryption
                title: i18n("Encryption")
                Encryption { objectName: "encryption"; width: parent.width; onReset: confirmReset.open(); id: crypto }
            }
            Card {
                title: i18n("Appearance")
                Row {
                    id: modes
                    width: parent.width
                    spacing: 8
                    Repeater {
                        model: [{ id: "system", name: i18n("System") }, { id: "light", name: i18n("Light") }, { id: "dark", name: i18n("Dark") }]
                        Press {
                            id: mode
                            required property var modelData
                            readonly property bool on: Theme.mode === modelData.id
                            objectName: "mode-" + modelData.id
                            width: (modes.width - 16) / 3
                            height: 44
                            role: Accessible.RadioButton
                            Accessible.checked: on
                            label: modelData.name
                            onClicked: Theme.setMode(modelData.id)
                            Rectangle { anchors.fill: parent; radius: 10; color: mode.on ? Theme.accentSoft : Theme.bg; border.width: 1; border.color: mode.on ? Theme.accent : Theme.line }
                            Txt { anchors.centerIn: parent; text: mode.label; px: 14.5; color: Theme.inkStrong; font.weight: mode.on ? Font.DemiBold : Font.Normal }
                        }
                    }
                }
                Grid {
                    id: pairs
                    width: parent.width
                    columns: width >= 440 ? 3 : 2
                    spacing: 8
                    Repeater {
                        model: Theme.pairs
                        Press {
                            id: pair
                            required property var modelData
                            readonly property bool on: Theme.pairId === modelData.id
                            objectName: "pair-" + modelData.id
                            width: (pairs.width - (pairs.columns - 1) * 8) / pairs.columns
                            height: 88
                            role: Accessible.RadioButton
                            Accessible.checked: on
                            label: modelData.name
                            onClicked: Theme.setPair(modelData.id)
                            Rectangle { anchors.fill: parent; radius: 10; color: Theme.bg; border.width: pair.on ? 2 : 1; border.color: pair.on ? Theme.accent : Theme.line }
                            Row {
                                id: halves
                                x: 8
                                y: 8
                                Repeater {
                                    model: [pair.modelData.light, pair.modelData.dark]
                                    Rectangle {
                                        id: half
                                        required property var modelData
                                        width: (pair.width - 16) / 2
                                        height: 42
                                        color: modelData.bg
                                        border.width: 1
                                        border.color: modelData.line
                                        Rectangle { x: 6; y: 8; width: parent.width * 0.55; height: 11; radius: 4; color: half.modelData.panel; border.width: 1; border.color: half.modelData.line }
                                        Rectangle { anchors { right: parent.right; rightMargin: 6 } y: 23; width: parent.width * 0.5; height: 11; radius: 4; color: half.modelData.accent }
                                    }
                                }
                            }
                            Txt { anchors { horizontalCenter: parent.horizontalCenter; bottom: parent.bottom; bottomMargin: 10 } text: pair.label; px: 13.5; color: Theme.inkStrong; font.weight: pair.on ? Font.DemiBold : Font.Normal }
                        }
                    }
                }
            }
            Card {
                title: i18n("Notifications")
                Txt { width: parent.width; text: i18n("Notifications say only that there are new messages, never who wrote or what.") }
                Press {
                    id: keep
                    objectName: "background"
                    width: parent.width
                    height: Math.max(48, keepText.implicitHeight + 8)
                    role: Accessible.CheckBox
                    Accessible.checked: Theme.background
                    label: i18n("Keep running after the window closes")
                    onClicked: Theme.background = !Theme.background
                    Rectangle { id: box; anchors.verticalCenter: parent.verticalCenter; width: 24; height: 24; radius: 6; color: Theme.background ? Theme.accent : Theme.panel; border.width: Theme.background ? 0 : 1; border.color: Theme.fieldLine
                        Glyph { anchors.centerIn: parent; visible: Theme.background; name: "check"; size: 18; tint: Theme.onAccent } }
                    Column {
                        id: keepText
                        anchors { left: box.right; right: parent.right; leftMargin: 12; verticalCenter: parent.verticalCenter }
                        Txt { width: parent.width; text: keep.label; px: 15; color: Theme.inkStrong }
                        Txt { width: parent.width; px: 12.5; color: Theme.muted; text: i18n("Otherwise you hear about new messages only while the app is open.") }
                    }
                }
                Btn { visible: Theme.background; width: parent.width; kind: "plain"; text: i18n("Quit %1", Core.brand.name); onClicked: Qt.quit() }
            }
            Card {
                title: i18n("About")
                Fact { name: Core.brand.name; value: i18n("Version %1", Core.brand.version) }
                Txt { width: parent.width; px: 13; text: i18n("Open source under the MIT licence. Fonts: Space Grotesk and IBM Plex Mono (OFL). Icons: Lucide (ISC). Encryption: vodozemac (Apache 2.0).") }
            }
            LegalFooter { width: parent.width }
        }
    }

    Sheet {
        id: confirmSignOut
        title: i18n("Sign out?")
        Txt { width: parent.width; px: 15; text: i18n("Your messages and keys are removed from this device. To read earlier messages after signing in again, you need another verified device or your recovery key.") }
        Btn { objectName: "confirmSignOut"; width: parent.width; kind: "danger"; text: i18n("Sign out"); onClicked: { confirmSignOut.close(); Core.call("signOut") } }
    }
    Sheet {
        id: confirmReset
        title: i18n("Start over with new keys?")
        Txt { width: parent.width; px: 15; text: i18n("This makes a new encryption identity. Your earlier messages can no longer be read, your other devices must be verified again, and everyone you chat with is told that your key changed.") }
        Btn { objectName: "confirmReset"; width: parent.width; kind: "danger"; text: i18n("Start over"); onClicked: { confirmReset.close(); crypto.setUp(true) } }
    }
}
