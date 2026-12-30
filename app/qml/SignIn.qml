import QtQuick
import QtQuick.Controls

// Signing in. The hosted (Krotri) build starts with Krotri Account, which it says is not available
// on Linux yet, and offers the user's own server second. The self-hosted build starts there.
Item {
    id: root
    objectName: "signInPage"
    readonly property bool hosted: Core.state.hosted
    // "start" (hosted build only), "server", "password", "code" (second step) or "pair"
    property string step: hosted ? "start" : "server"
    property string error
    property string notice
    // A new error scrolls up into view: on a short window the person may be further down the page.
    onErrorChanged: if (error !== "") Qt.callLater(() => { flick.contentY = Math.max(0, Math.min(flick.contentY, page.y + errorNotice.y - 8)) })
    property bool busy: false
    property bool recovery: false
    property var server: ({})
    // An account that has ended while its messages are still on this device.
    property bool ended: !!Core.state.expired

    function run(method, args, done) {
        error = ""
        busy = true
        Core.call(method, args, (result, failure) => {
            busy = false
            if (failure) {
                error = failure.message
                const field = method === "signIn" ? password : method === "mfa" ? code : null
                if (field) field.input.forceActiveFocus()
            }
            else if (done) done(result)
        })
    }
    function check() {
        run("checkServer", { server: address.text, username: name.text }, found => {
            server = found
            if (found.method === "password") {
                step = "password"
                ;(name.text ? password : name).input.forceActiveFocus()
            } else if (found.method === "sso") {
                step = "pair"
                error = i18n("This account signs in through your organisation. Pair this device from the web app instead.")
            } else {
                error = i18n("This server uses hosted sign-in, which is not available on Linux yet.")
            }
        })
    }
    function signIn() {
        run("signIn", { server: server.server, username: name.text, password: password.text }, answer => {
            if (answer.mfa) {
                step = "code"
                code.input.forceActiveFocus()
            }
        })
        password.text = ""
    }
    // A secret is typed again for each try, and does not wait on a page that was left.
    property string before
    onStepChanged: {
        if (step !== "password") password.text = ""
        if (step !== "code") code.text = ""
        if (step !== "pair") pairing.text = ""
        if (before === "code") Core.call("cancelSignIn", {}, () => {})
        before = step
    }

    // It is known at once after a session ends, and a moment later when the app starts.
    Component.onCompleted: offerOld()
    onEndedChanged: offerOld()
    function offerOld() {
        const old = Core.state.expired
        if (old && !busy && address.text === "" && (step === "start" || step === "server")) {
            address.text = old.server
            name.text = old.username
            step = "server"
        }
    }

    Sheet {
        id: confirmForget
        title: i18n("Remove the old account?")
        Txt { width: parent.width; px: 15; text: i18n("Your messages and keys are removed from this device. To read earlier messages after signing in again, you need another verified device or your recovery key.") }
        Btn {
            objectName: "confirmForget"
            width: parent.width
            kind: "danger"
            text: i18n("Remove")
            onClicked: {
                confirmForget.close()
                root.run("signOut", {}, () => { address.text = ""; name.text = ""; root.notice = "" })
            }
        }
    }

    Flickable {
        id: flick
        anchors.fill: parent
        contentHeight: Math.max(height, page.implicitHeight + 32)
        boundsBehavior: Flickable.StopAtBounds
        ScrollBar.vertical: Bar {}

        Column {
            id: page
            width: Math.min(400, parent.width - 40)
            x: (parent.width - width) / 2
            y: Math.max(16, (flick.height - implicitHeight) / 2)
            spacing: 14

            Image {
                anchors.horizontalCenter: parent.horizontalCenter
                source: "qrc:/brand/appicon.svg"
                sourceSize: Qt.size(144, 144)
                width: 72; height: 72
                Accessible.ignored: true
            }
            Txt {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                text: Core.brand.name
                px: 28
                font.weight: Font.Bold
                color: Theme.inkStrong
                Accessible.role: Accessible.Heading
            }
            Txt {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                text: i18n("End-to-end encrypted chat")
                px: 15
                bottomPadding: 10
            }
            Notice { width: parent.width; visible: root.notice !== ""; tone: "warning"; text: root.notice }
            Notice { id: errorNotice; objectName: "signInError"; width: parent.width; visible: root.error !== ""; tone: "danger"; text: root.error }

            // --- The hosted build's first page ---
            Column {
                visible: root.step === "start"
                width: parent.width
                spacing: 14
                Btn { objectName: "hostedSignIn"; width: parent.width; enabled: false; text: i18n("Krotri Account: not on Linux yet") }
                Txt {
                    width: parent.width
                    horizontalAlignment: Text.AlignHCenter
                    text: i18n("You cannot use your Krotri Account in this app yet. Until then, sign in to %1 on the web or on Android.", Core.brand.name)
                }
                Btn { objectName: "useSelfHosted"; width: parent.width; kind: "plain"; text: i18n("Use a self-hosted server"); onClicked: { root.step = "server"; address.input.forceActiveFocus() } }
            }

            // --- The user's own server ---
            Column {
                visible: root.step === "server"
                width: parent.width
                spacing: 14
                Txt {
                    visible: root.hosted
                    width: parent.width
                    text: i18n("For a KyMessages server that you or your organisation runs. Do not enter your Krotri password here.")
                }
                Field {
                    id: address
                    objectName: "server"
                    width: parent.width
                    label: i18n("Server address")
                    placeholder: "chat.example.com"
                    input.inputMethodHints: Qt.ImhUrlCharactersOnly | Qt.ImhNoAutoUppercase
                    onAccepted: if (next.enabled) root.check()
                }
                Btn { id: next; objectName: "continue"; width: parent.width; text: i18n("Continue"); busy: root.busy; enabled: !busy && address.text.trim() !== ""; onClicked: root.check() }
                Btn { objectName: "usePairing"; width: parent.width; kind: "plain"; text: i18n("Enter a pairing code"); onClicked: { root.error = ""; root.step = "pair" } }
                Btn { objectName: "forget"; visible: root.ended; width: parent.width; kind: "plain"; text: i18n("Remove the old account from this device"); enabled: !root.busy; onClicked: confirmForget.open() }
                Btn { objectName: "backToStart"; visible: root.hosted; width: parent.width; kind: "plain"; text: i18n("Back to Krotri Account"); onClicked: { root.error = ""; root.step = "start" } }
            }
            Column {
                visible: root.step === "password"
                width: parent.width
                spacing: 14
                Txt { width: parent.width; text: root.server.server ?? ""; font.family: Theme.mono; px: 13; wrapMode: Text.WrapAnywhere }
                Field {
                    id: name
                    objectName: "username"
                    width: parent.width
                    label: root.server.email ? i18n("Email address") : i18n("Username")
                    input.inputMethodHints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
                    onAccepted: password.input.forceActiveFocus()
                }
                Field { id: password; objectName: "password"; width: parent.width; secret: true; label: i18n("Password"); onAccepted: if (go.enabled) root.signIn() }
                Btn { id: go; objectName: "signIn"; width: parent.width; text: root.busy ? i18n("Signing in…") : i18n("Sign in"); busy: root.busy; enabled: !busy && name.text !== "" && password.text !== ""; onClicked: root.signIn() }
                Btn { objectName: "changeServer"; width: parent.width; kind: "plain"; text: i18n("Change server"); onClicked: { root.error = ""; root.step = "server" } }
            }
            Column {
                visible: root.step === "code"
                width: parent.width
                spacing: 14
                Txt { width: parent.width; text: root.server.server ?? ""; font.family: Theme.mono; px: 13; wrapMode: Text.WrapAnywhere }
                Field {
                    id: code
                    objectName: "code"
                    width: parent.width
                    mono: true
                    label: root.recovery ? i18n("Single-use recovery code") : i18n("6-digit authenticator code")
                    onAccepted: if (verify.enabled) verify.clicked()
                }
                Btn {
                    id: verify
                    objectName: "verifyCode"
                    width: parent.width
                    text: i18n("Verify")
                    busy: root.busy
                    enabled: !busy && code.text.trim() !== ""
                    onClicked: { root.run("mfa", { code: code.text, recovery: root.recovery }); code.text = "" }
                }
                Btn {
                    width: parent.width
                    kind: "plain"
                    text: root.recovery ? i18n("Use an authenticator code instead") : i18n("Use a recovery code instead")
                    onClicked: { root.recovery = !root.recovery; code.text = ""; root.error = "" }
                }
                Btn { objectName: "backToPassword"; width: parent.width; kind: "plain"; text: i18n("Back"); onClicked: { root.error = ""; root.step = "password" } }
            }
            Column {
                visible: root.step === "pair"
                width: parent.width
                spacing: 14
                Txt { width: parent.width; text: i18n("In the web app, open Settings, then Phones & apps, and add a device. Copy the code shown there.") }
                Field { id: pairing; objectName: "pairing"; width: parent.width; mono: true; label: i18n("Pairing code or link"); onAccepted: if (pair.enabled) pair.clicked() }
                Btn { id: pair; objectName: "pairGo"; width: parent.width; text: i18n("Pair this device"); busy: root.busy; enabled: !busy && pairing.text.trim() !== ""; onClicked: { root.run("pair", { code: pairing.text }); pairing.text = "" } }
                Btn { objectName: "backToServer"; width: parent.width; kind: "plain"; text: i18n("Back"); onClicked: { root.error = ""; root.step = "server" } }
            }

            Btn {
                objectName: "tryDemo"
                width: parent.width
                kind: "plain"
                text: i18n("Try demo")
                enabled: !root.busy
                onClicked: root.run("demo", {})
                // One page has one way on: the demo is offered where signing in starts.
                visible: root.step === "start" || !root.hosted
            }
            Item { width: 1; height: 6 }
            LegalFooter { width: parent.width }
        }
    }
}
