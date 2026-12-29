import QtQuick
import org.kde.prison as Prison

// This device's encryption: setting it up, verifying this or another device, and contacts
// whose keys changed.
Column {
    id: root
    spacing: 12
    property var status: ({ state: "", changes: [], fingerprint: "", device_id: "", problem: "", reregistered: false })
    // "", "key", "join", "joined", "offer", "saved" (the new recovery key is on screen, and nothing is
    // published yet), "publish" (it was saved), "left" (it was not, and is gone), "first" (the question
    // before setting up) or "notFirst". Each secret lives no longer than its mode.
    property string mode
    property string error
    property string notice
    property string recoveryKey
    property string code
    property var offer: null
    property bool busy: false
    readonly property bool demo: !!Core.state.demo
    signal reset

    property int asked: 0
    property int polls: 0 // left, for the device just approved
    // An earlier answer says nothing while a new check runs, and a failed check is an answer of its own.
    function load() {
        const n = ++asked
        status = Object.assign({}, status, { state: "", problem: "" })
        Core.call("cryptoStatus", {}, (found, failure) => {
            if (n === asked) status = found ?? Object.assign({}, status, { state: "unchecked", problem: failure.message })
        })
    }
    function run(method, args, done) {
        error = ""
        notice = ""
        busy = true
        Core.call(method, args, (result, failure) => {
            busy = false
            if (failure) error = failure.message
            else if (done) done(result)
            load()
        })
    }
    function setUp(again) {
        run("setup", { reset: again }, made => {
            if (!shown) return Core.call("cancelSetup", {}, () => {})
            recoveryKey = made.recovery_key
            mode = "saved"
        })
    }
    // The new identity is published only now that its recovery key is saved.
    function publish() {
        mode = "publish"
        run("confirmSetup", {}, () => { mode = "" })
    }
    function stop() {
        if (mode === "offer") Core.call("cancelOffer", {}, () => {})
        if (mode === "joined") Core.call("cancelJoin", {}, () => {})
        if (mode === "saved" || mode === "publish") Core.call("cancelSetup", {}, () => {})
        mode = code = error = ""
    }
    onModeChanged: {
        if (mode !== "key") typedKey.text = ""
        if (mode !== "join") joinText.text = ""
        if (mode !== "offer") offer = null
        if (mode !== "saved") recoveryKey = ""
    }
    // No secret waits on a page that was left or in a window that was hidden, for whoever opens it next.
    readonly property bool shown: visible && Window.visibility !== Window.Hidden
    onShownChanged: {
        if (shown) return
        polls = 0
        if (mode === "saved") { stop(); mode = "left"; notice = "" }
        else if (mode === "publish") { if (!busy) stop() }
        else if (mode === "first" || mode === "notFirst") mode = ""
        else if (mode === "key" || mode === "join" || mode === "offer") stop()
    }
    Component.onCompleted: load()
    Component.onDestruction: stop()
    Connections { target: Core; function onEvent(name) { if (name === "crypto") root.load() } }

    // The other device answers in its own time.
    Timer {
        interval: 2000
        repeat: true
        running: (root.mode === "offer" && root.code === "" || root.mode === "joined") && !root.busy
        onTriggered: {
            if (root.mode === "offer") Core.call("pollOffer", {}, (peer, failure) => { if (failure) { root.stop(); root.error = failure.message } else if (root.mode === "offer") root.code = peer.code })
            else Core.call("finishJoin", {}, (end, failure) => {
                if (failure) { root.stop(); root.error = failure.message }
                else if (end.done) { root.stop(); root.notice = i18np("This device is verified. %1 message key was restored.", "This device is verified. %1 message keys were restored.", end.restored); root.load() }
            })
        }
    }

    // An approved device still has to finish by itself.
    Timer {
        interval: 3000
        repeat: true
        running: root.polls > 0 && !root.busy
        onTriggered: {
            root.polls--
            Core.call("pollApproved", {}, end => { if (end?.verified && root.polls > 0) { root.polls = 0; root.notice = i18n("Your other device is verified.") } })
        }
    }

    Row {
        width: parent.width
        spacing: 10
        Glyph {
            name: root.status.state === "verified" ? "shield-check" : "shield-alert"
            tint: root.status.state === "verified" ? Theme.success : Theme.warning
        }
        Txt {
            objectName: "cryptoState"
            width: parent.width - 32
            px: 15
            color: Theme.inkStrong
            text: root.demo ? i18n("This demo device is verified. Its keys are thrown away when the demo ends.")
                : root.status.state === "verified" ? i18n("This device is verified.")
                : root.status.state === "none" ? i18n("Encryption is not set up for this account yet.")
                : root.status.state === "moved" && root.status.problem ? i18n("This device's encryption identity could not be found on the server.")
                : root.status.state === "moved" ? i18n("Your encryption identity changed on another device. Verify this device again.")
                : root.status.state === "unverified" ? i18n("This device is not verified yet, so it cannot read or send messages.") 
                : root.status.state === "unchecked" ? i18n("Whether this device is verified could not be checked.") : i18n("Checking…")
        }
    }
    Txt {
        width: parent.width
        visible: root.status.device_id !== "" && !root.demo
        text: i18n("Device ID: %1", root.status.device_id)
        px: 12
        font.family: Theme.mono
        color: Theme.muted
        wrapMode: Text.WrapAnywhere
    }
    Notice { objectName: "cryptoError"; width: parent.width; visible: root.error !== ""; tone: "danger"; text: root.error }
    Notice { objectName: "cryptoProblem"; width: parent.width; visible: !!root.status.problem; tone: "danger"; text: root.status.problem ?? "" }
    Btn { objectName: "checkAgain"; visible: root.mode === "" && (root.status.state === "unchecked" || !!root.status.problem); width: parent.width; kind: "plain"; text: i18n("Check again"); onClicked: root.load() }
    Notice { objectName: "cryptoNotice"; width: parent.width; visible: root.notice !== ""; icon: "check"; text: root.notice }
    Notice {
        width: parent.width
        visible: root.status.reregistered
        tone: "warning"
        text: i18n("The server no longer knew this device, so it was registered again. Some earlier messages may not be readable here.")
        action: i18n("Dismiss")
        onActed: root.run("dismissReregistered", {})
    }

    // --- Contacts whose keys changed ---
    Repeater {
        model: root.status.changes
        Rectangle {
            id: change
            required property var modelData
            width: root.width
            height: about.implicitHeight + 24
            radius: 10
            color: Theme.warningSoft
            Column {
                id: about
                x: 12
                y: 12
                width: parent.width - 24
                spacing: 8
                Txt { width: parent.width; color: Theme.inkStrong; font.weight: Font.DemiBold; text: i18n("Encryption key changed for %1", change.modelData.user_id); wrapMode: Text.Wrap }
                Txt { width: parent.width; text: i18n("This happens when someone resets their encryption. It could also be someone else reading along. Check with them before you accept.") }
                Txt { width: parent.width; px: 12; font.family: Theme.mono; wrapMode: Text.WrapAnywhere; text: i18n("Before: %1", change.modelData.pinned) }
                Txt { width: parent.width; px: 12; font.family: Theme.mono; wrapMode: Text.WrapAnywhere; text: i18n("Now: %1", change.modelData.candidate) }
                Btn { width: parent.width; kind: "plain"; text: i18n("Accept new key"); busy: root.busy; onClicked: root.run("acceptChange", { change: change.modelData }) }
            }
        }
    }

    // --- The recovery key, once ---
    Column {
        visible: root.mode === "saved"
        width: parent.width
        spacing: 12
        Txt { width: parent.width; color: Theme.inkStrong; text: i18n("Save this recovery key now. It is the only way back to your messages if you lose your devices, and it is not shown again. It is hidden when you leave this page.") }
        Rectangle {
            width: parent.width
            height: secret.implicitHeight + 24
            radius: 10
            color: Theme.panel
            border.width: 1
            border.color: Theme.line
            // Not selectable: a selection is a copy that nothing takes back.
            Txt { id: secret; objectName: "recoveryKey"; x: 12; y: 12; width: parent.width - 24; text: root.recoveryKey; color: Theme.inkStrong; wrapMode: Text.Wrap; font.family: Theme.mono; px: 16; Accessible.name: i18n("Recovery key") + " " + text }
        }
        Btn { objectName: "copyRecoveryKey"; width: parent.width; kind: "plain"; icon: "copy"; text: i18n("Copy recovery key"); onClicked: { Core.copy(root.recoveryKey, true); root.notice = i18n("Recovery key copied. Paste it somewhere safe now: it leaves the clipboard after 2 minutes.") } }
        Btn { objectName: "recoverySaved"; width: parent.width; text: i18n("I saved my recovery key"); onClicked: root.publish() }
    }
    Btn { objectName: "publishAgain"; visible: root.mode === "publish"; width: parent.width; text: root.busy ? i18n("Setting up…") : i18n("Try again"); busy: root.busy; onClicked: root.publish() }
    Column {
        visible: root.mode === "left"
        width: parent.width
        spacing: 12
        Notice { objectName: "recoveryLeft"; width: parent.width; tone: "warning"; text: i18n("Your recovery key was hidden when you left this page, so nothing was changed. Start again when you can save it.") }
        Btn { objectName: "leftOk"; width: parent.width; text: i18n("OK"); onClicked: root.mode = "" }
    }

    // --- Setting up ---
    Btn { objectName: "setUp"; visible: root.mode === "" && root.status.state === "none"; width: parent.width; text: root.busy ? i18n("Setting up…") : i18n("Set up encryption"); busy: root.busy; onClicked: { root.error = root.notice = ""; root.mode = "first" } }
    // Asked at each attempt: a server that shows no identity must not make a second one appear.
    Column {
        visible: root.mode === "first"
        width: parent.width
        spacing: 12
        Txt { width: parent.width; color: Theme.inkStrong; text: i18n("Do you use Chat for the first time with this account?") }
        Btn { objectName: "firstYes"; width: parent.width; text: root.busy ? i18n("Setting up…") : i18n("Yes, set up encryption"); busy: root.busy; onClicked: root.setUp(false) }
        Btn { objectName: "firstNo"; width: parent.width; kind: "plain"; text: i18n("No, I used it before"); enabled: !root.busy; onClicked: root.mode = "notFirst" }
    }
    Column {
        visible: root.mode === "notFirst"
        width: parent.width
        spacing: 12
        Notice { objectName: "notFirst"; width: parent.width; tone: "warning"; text: i18n("Then this account should already have an encryption identity, but the server does not show one. Nothing was changed. Ask whoever runs the server, and check again later.") }
        Btn { objectName: "notFirstCheck"; width: parent.width; text: i18n("Check again"); onClicked: { root.mode = ""; root.load() } }
    }

    // --- Verifying this device ---
    Column {
        visible: root.mode === "" && (root.status.state === "unverified" || root.status.state === "moved")
        width: parent.width
        spacing: 10
        Btn { objectName: "joinStart"; width: parent.width; text: i18n("Verify with another device"); onClicked: { root.error = root.notice = ""; root.mode = "join" } }
        Btn { objectName: "keyStart"; width: parent.width; kind: "plain"; text: i18n("Use recovery key"); onClicked: { root.error = root.notice = ""; root.mode = "key" } }
        Btn { width: parent.width; kind: "plain"; text: i18n("I lost my devices and my key"); onClicked: root.reset() }
    }
    Column {
        visible: root.mode === "key"
        width: parent.width
        spacing: 12
        Field { id: typedKey; objectName: "typedKey"; width: parent.width; mono: true; label: i18n("Recovery key") }
        Btn {
            objectName: "keyVerify"
            width: parent.width
            text: root.busy ? i18n("Verifying…") : i18n("Verify this device")
            busy: root.busy
            enabled: !busy && typedKey.text.trim() !== ""
            onClicked: { root.run("recover", { key: typedKey.text }, end => { root.mode = ""; root.notice = i18np("This device is verified. %1 message key was restored.", "This device is verified. %1 message keys were restored.", end.restored) }); typedKey.text = "" }
        }
    }
    Column {
        visible: root.mode === "join"
        width: parent.width
        spacing: 12
        Txt { width: parent.width; text: i18n("On a device that is already verified, open the encryption settings and choose to verify another device. Copy the code from there and paste it here.") }
        Field { id: joinText; objectName: "joinText"; width: parent.width; mono: true; label: i18n("Verification code") }
        Btn { objectName: "joinGo"; width: parent.width; text: i18n("Continue"); busy: root.busy; enabled: !busy && joinText.text.trim() !== ""; onClicked: { root.run("join", { text: joinText.text }, made => {
            if (root.mode !== "join") return Core.call("cancelJoin", {}, () => {})
            root.code = made.code
            root.mode = "joined"
        }); joinText.text = "" } }
    }

    // --- Verifying another device ---
    Btn {
        objectName: "offerStart"
        visible: root.mode === "" && root.status.state === "verified" && !root.demo
        width: parent.width
        kind: "plain"
        text: i18n("Verify another device")
        busy: root.busy
        onClicked: root.run("offer", {}, made => {
            if (!root.shown) return Core.call("cancelOffer", {}, () => {})
            root.offer = made
            root.code = ""
            root.mode = "offer"
        })
    }
    Column {
        visible: root.mode === "offer" && root.code === ""
        width: parent.width
        spacing: 12
        Txt { width: parent.width; text: i18n("Scan this with your other device, or copy the code and paste it there. The code works for a few minutes.") }
        Rectangle {
            anchors.horizontalCenter: parent.horizontalCenter
            width: Math.min(260, parent.width)
            height: width
            radius: 10
            color: "white"
            Prison.Barcode { anchors { fill: parent; margins: 14 } barcodeType: Prison.Barcode.QRCode; content: root.offer?.text ?? ""; Accessible.role: Accessible.Graphic; Accessible.name: i18n("Device verification QR code") }
        }
        Btn { width: parent.width; kind: "plain"; icon: "copy"; text: i18n("Copy verification code"); onClicked: Core.copy(root.offer.text, true) }
        Txt { width: parent.width; text: i18n("Waiting for the other device…"); color: Theme.muted }
    }
    Column {
        visible: root.code !== "" && (root.mode === "offer" || root.mode === "joined")
        width: parent.width
        spacing: 12
        Txt { width: parent.width; text: root.mode === "offer" ? i18n("Approve only if your other device shows exactly this code:") : i18n("Check that your other device shows exactly this code, and approve there:") }
        Txt { objectName: "sasCode"; width: parent.width; horizontalAlignment: Text.AlignHCenter; text: root.code; px: 28; font.family: Theme.mono; font.weight: Font.Medium; color: Theme.inkStrong }
        Btn { objectName: "approve"; visible: root.mode === "offer"; width: parent.width; text: i18n("Codes match: approve"); busy: root.busy; onClicked: root.run("approve", { code: root.code }, () => { root.mode = root.code = ""; root.notice = i18n("Approved. Your other device is finishing."); root.polls = 40 }) }
        Txt { visible: root.mode === "joined"; width: parent.width; text: i18n("Waiting for approval…"); color: Theme.muted }
    }
    Btn { visible: root.mode === "key" || root.mode === "join" || root.mode === "joined" || root.mode === "offer" || (root.mode === "publish" && !root.busy); width: parent.width; kind: "plain"; text: i18n("Cancel"); objectName: "cancelCrypto"; onClicked: root.stop() }
}
