import QtQuick
import QtQuick.Controls

// A labelled one-line text field.
Column {
    id: root
    property string label
    property alias text: input.text
    property alias placeholder: input.placeholderText
    property alias input: input
    property bool secret: false
    property bool mono: false // for codes and keys, which a keyboard must not learn
    signal accepted
    spacing: 6

    Txt { text: root.label; visible: text !== ""; px: 13; color: Theme.ink; width: root.width; Accessible.ignored: true }
    TextField {
        id: input
        width: root.width
        height: Math.max(44, implicitHeight)
        leftPadding: 12
        rightPadding: 12
        topPadding: 10
        bottomPadding: 10
        color: Theme.inkStrong
        placeholderTextColor: Theme.muted
        selectionColor: Theme.accent
        selectedTextColor: Theme.onAccent
        font.family: root.mono ? Theme.mono : Theme.font
        font.pixelSize: Math.round(16 * Theme.scale)
        echoMode: root.secret ? TextInput.Password : TextInput.Normal
        inputMethodHints: root.secret ? Qt.ImhSensitiveData | Qt.ImhNoPredictiveText | Qt.ImhNoAutoUppercase
                        : root.mono ? Qt.ImhSensitiveData | Qt.ImhNoPredictiveText | Qt.ImhNoAutoUppercase : Qt.ImhNone
        Accessible.name: root.label || placeholderText
        Accessible.passwordEdit: root.secret
        onAccepted: root.accepted()
        background: Rectangle {
            radius: 10
            color: Theme.panel
            border.width: input.activeFocus ? 2 : 1
            border.color: input.activeFocus ? Theme.accent : Theme.fieldLine
        }
    }
}
