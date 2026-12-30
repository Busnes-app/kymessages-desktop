import QtQuick

// Text in the app's type: plain, never interpreted as markup.
Text {
    property real px: 14
    textFormat: Text.PlainText
    color: Theme.ink
    font.family: Theme.font
    font.pixelSize: Math.round(px * Theme.scale)
    wrapMode: Text.Wrap
    linkColor: Theme.accent
}
