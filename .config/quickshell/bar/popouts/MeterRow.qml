import QtQuick
import "../../common"

// One line of the cpu, memory and disk popouts: label, thin bar, value. The
// value sits in a fixed width column so the bar does not move when "9%" turns
// into "10%". A placeholder keeps the row's place in a list that has no data yet.
Item {
    id: root

    property string icon: ""
    property string label
    property string value
    property real frac: -1              // < 0: no bar
    property bool level: true
    property int valueWidth: 64
    property color valueColor: Theme.bright
    property bool placeholder: false

    width: parent ? parent.width : 0
    height: 16

    Icon {
        id: ico
        visible: root.icon !== "" && !root.placeholder
        name: root.icon
        size: 12
        color: Theme.text
        anchors.verticalCenter: parent.verticalCenter
    }
    Text {
        anchors {
            left: root.icon !== "" ? ico.right : parent.left
            leftMargin: root.icon !== "" ? 6 : 0
            right: meter.visible ? meter.left : val.left; rightMargin: 10
            verticalCenter: parent.verticalCenter
        }
        visible: !root.placeholder
        text: root.label
        elide: Text.ElideRight
        font.family: Theme.font; font.pixelSize: 11
        color: Theme.text
    }
    Meter {
        id: meter
        visible: root.frac >= 0 || root.placeholder
        opacity: root.placeholder ? 0.4 : 1
        frac: root.placeholder ? 0 : root.frac
        level: root.level
        width: 90
        anchors { right: parent.right; rightMargin: root.valueWidth + 10; verticalCenter: parent.verticalCenter }
    }
    Text {
        id: val
        width: root.valueWidth
        anchors { right: parent.right; verticalCenter: parent.verticalCenter }
        visible: !root.placeholder
        horizontalAlignment: Text.AlignRight
        text: root.value
        elide: Text.ElideLeft
        font.family: Theme.font; font.pixelSize: 11
        color: root.valueColor
    }
}
