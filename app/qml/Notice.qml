import QtQuick

// A line of news with an icon and at most one action. tone: "info", "warning" or "danger".
Rectangle {
    id: root
    property string text
    property string icon: tone === "info" ? "message-circle" : "circle-alert"
    property string tone: "info"
    property string action
    property bool square: false
    signal acted
    readonly property color strong: tone === "danger" ? Theme.danger : tone === "warning" ? Theme.warning : Theme.accent
    color: tone === "danger" ? Theme.dangerSoft : tone === "warning" ? Theme.warningSoft : Theme.accentSoft
    radius: square ? 0 : 10
    implicitHeight: flow.implicitHeight + 16
    Accessible.role: Accessible.StaticText
    Accessible.name: text

    Flow {
        id: flow
        anchors { left: parent.left; right: parent.right; verticalCenter: parent.verticalCenter; leftMargin: 14; rightMargin: 8 }
        spacing: 10
        // The action sits beside the words while they keep a readable width.
        readonly property bool wide: width - button.width - 40 >= Math.min(words.implicitWidth, 170)
        Row {
            width: flow.wide && button.visible ? flow.width - button.width - 10 : flow.width
            height: Math.max(words.height, flow.wide && button.visible ? button.height : 0)
            spacing: 10
            Glyph { name: root.icon; size: 20; tint: root.strong; anchors.verticalCenter: parent.verticalCenter }
            Txt { id: words; width: parent.width - 30; text: root.text; color: Theme.inkStrong; px: 13.5; anchors.verticalCenter: parent.verticalCenter }
        }
        Btn { id: button; visible: root.action !== ""; kind: "plain"; text: root.action; onClicked: root.acted() }
    }
}
