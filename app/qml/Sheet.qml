import QtQuick
import QtQuick.Controls

// A dialog: the whole window on a phone, a centred panel on a wide one. Its content scrolls.
Popup {
    id: root
    property string title
    default property alias content: column.data
    readonly property bool full: parent && parent.width < 600
    parent: Overlay.overlay
    x: Math.round((parent.width - width) / 2)
    y: full ? 0 : Math.round((parent.height - height) / 2)
    width: full ? parent.width : Math.min(480, parent.width - 48)
    height: full ? parent.height : Math.min(parent.height - 32, 64 + column.implicitHeight + 24)
    modal: true
    focus: true
    padding: 0
    closePolicy: Popup.CloseOnEscape | Popup.CloseOnPressOutside
    Overlay.modal: Rectangle { color: "#73000000" }
    background: Rectangle { color: Theme.bg; radius: root.full ? 0 : 14; border.width: root.full ? 0 : 1; border.color: Theme.line }

    contentItem: Item {
        Accessible.role: Accessible.Dialog
        Accessible.name: root.title
        Txt {
            anchors { left: parent.left; right: close.left; verticalCenter: close.verticalCenter; leftMargin: 20 }
            text: root.title
            color: Theme.inkStrong
            px: 18
            font.weight: Font.DemiBold
            wrapMode: Text.NoWrap
            elide: Text.ElideRight
            Accessible.role: Accessible.Heading
        }
        IconButton { id: close; anchors { right: parent.right; top: parent.top; margins: 8 } icon: "x"; label: i18n("Close"); onClicked: root.close() }
        Flickable {
            anchors { left: parent.left; right: parent.right; top: close.bottom; bottom: parent.bottom; topMargin: 4 }
            contentHeight: column.implicitHeight + 24
            boundsBehavior: Flickable.StopAtBounds
            clip: true
            ScrollBar.vertical: Bar {}
            Column {
                id: column
                x: 20
                width: parent.width - 40
                spacing: 14
            }
        }
    }
}
