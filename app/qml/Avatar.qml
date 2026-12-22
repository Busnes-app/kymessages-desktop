import QtQuick

// A person's initials, or a channel's sign.
Rectangle {
    id: root
    property string name
    property string icon
    property int size: 40
    implicitWidth: size
    implicitHeight: size
    radius: icon ? 12 : size / 2
    color: Theme.accentSoft
    Accessible.ignored: true

    Glyph { anchors.centerIn: parent; visible: root.icon !== ""; name: root.icon; size: Math.round(root.size * 0.5); tint: Theme.accent }
    Txt {
        anchors.centerIn: parent
        visible: root.icon === ""
        text: root.name.trim().split(/\s+/).slice(0, 2).map(word => Array.from(word)[0] ?? "").join("").toUpperCase() || "?"
        color: Theme.accent
        px: root.size * 0.36 / Theme.scale
        font.weight: Font.DemiBold
    }
}
