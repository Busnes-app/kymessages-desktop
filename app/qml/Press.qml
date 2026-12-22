import QtQuick

// Everything a tappable item needs: pointer, keyboard, focus ring and accessibility.
// Subclasses draw themselves with `hovered` and `pressed`.
Item {
    id: root
    property string label
    property real corner: 10
    property int role: Accessible.Button
    readonly property alias hovered: hover.hovered
    readonly property alias pressed: tap.pressed
    signal clicked
    signal held

    activeFocusOnTab: enabled
    opacity: enabled ? 1 : 0.55
    Accessible.role: role
    Accessible.name: label
    Accessible.focusable: true
    Accessible.onPressAction: if (root.enabled) root.clicked()
    Keys.onReturnPressed: root.clicked()
    Keys.onEnterPressed: root.clicked()
    Keys.onSpacePressed: root.clicked()

    HoverHandler { id: hover; cursorShape: Qt.PointingHandCursor }
    TapHandler {
        id: tap
        gesturePolicy: TapHandler.ReleaseWithinBounds
        onTapped: root.clicked()
        onLongPressed: root.held()
    }
    FocusRing { corner: root.corner; z: 1 }
}
