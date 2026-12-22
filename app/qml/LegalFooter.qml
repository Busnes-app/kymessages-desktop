import QtQuick

// The suite's footer: the legal links directly above the operator line. The self-hosted brand
// has no legal pages and shows the line alone.
Column {
    id: root

    component Link: Press {
        id: link
        property string url
        role: Accessible.Link
        implicitWidth: words.implicitWidth + 16
        implicitHeight: 44
        onClicked: Qt.openUrlExternally(url)
        Txt { id: words; anchors.centerIn: parent; text: link.label; color: Theme.accent; px: 13; font.underline: true }
    }

    Row {
        anchors.horizontalCenter: parent.horizontalCenter
        visible: Core.brand.eulaUrl !== ""
        Link { objectName: "eula"; label: i18n("EULA"); url: Core.brand.eulaUrl }
        Txt { anchors.verticalCenter: parent.verticalCenter; text: "·"; px: 13; Accessible.ignored: true }
        Link { objectName: "privacy"; label: i18n("Privacy Policy"); url: Core.brand.privacyUrl }
    }
    Txt {
        objectName: "operatorLine"
        width: root.width
        horizontalAlignment: Text.AlignHCenter
        px: 13
        text: Core.brand.operatorLine // from the brand, not translated
    }
}
