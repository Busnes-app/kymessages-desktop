import QtQuick
import QtQuick.Window

// An outline icon from icons/, in any colour.
// Sized by `size` alone: an Image's own implicit size is in device pixels and would grow it.
Item {
    id: root
    property string name
    property color tint: Theme.inkStrong
    property int size: 22
    implicitWidth: size
    implicitHeight: size
    Accessible.ignored: true

    Image {
        anchors.fill: parent
        fillMode: Image.PreserveAspectFit
        source: root.name ? "image://icon/" + root.name + "/" + root.tint.toString().slice(1) : ""
        sourceSize: Qt.size(Math.ceil(root.size * Screen.devicePixelRatio), Math.ceil(root.size * Screen.devicePixelRatio))
    }
}
