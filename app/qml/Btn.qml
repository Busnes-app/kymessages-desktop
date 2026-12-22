import QtQuick

// A text button. kind: "primary", "plain" or "danger".
Press {
    id: root
    property string text
    property string icon
    property string kind: "primary"
    property bool busy: false
    // A primary button that cannot be used turns grey, so that its words stay readable.
    readonly property bool off: kind === "primary" && !enabled
    readonly property color fg: off ? Theme.ink : kind === "primary" ? Theme.onAccent : kind === "danger" ? Theme.danger : Theme.inkStrong
    label: text
    enabled: !busy
    opacity: enabled || off ? 1 : 0.55
    implicitWidth: row.implicitWidth + 36
    implicitHeight: Math.max(44, words.implicitHeight + 20)

    Rectangle {
        anchors.fill: parent
        radius: root.corner
        color: root.off ? Theme.panelHover : root.kind === "primary" ? Theme.accent : root.kind === "danger" ? Theme.dangerSoft
                                       : root.hovered ? Theme.panelHover : "transparent"
        border.width: root.kind === "primary" && !root.off ? 0 : 1
        border.color: root.kind === "danger" ? Theme.danger : Theme.line
        opacity: root.pressed ? 0.8 : 1
    }
    Row {
        id: row
        anchors.centerIn: parent
        spacing: 8
        Glyph {
            anchors.verticalCenter: parent.verticalCenter
            visible: root.icon !== ""
            name: root.icon
            size: 18
            tint: root.fg
        }
        Txt {
            id: words
            anchors.verticalCenter: parent.verticalCenter
            // Wraps only when the button is narrower than its words.
            width: Math.min(implicitWidth, root.width - 24 - (root.icon ? 26 : 0))
            horizontalAlignment: Text.AlignHCenter
            text: root.text
            color: root.fg
            px: 15
            font.weight: Font.Medium
        }
    }
}
