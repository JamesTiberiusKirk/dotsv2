import QtQuick

// A thin bar. `level` colours it by how full it is; switch it off for bars
// that compare rows to each other, where "full" is not bad.
Rectangle {
    id: root

    property real frac: 0
    property bool level: true
    readonly property real shown: Math.max(0, Math.min(1, frac))
    readonly property color levelColor: !level ? Theme.accent
        : shown > 0.9 ? Theme.urgent : shown > 0.75 ? Theme.warn : Theme.accent

    implicitWidth: 90
    height: 4; radius: 2
    color: Theme.track

    Rectangle {
        width: root.width * root.shown
        height: parent.height; radius: parent.radius
        color: root.levelColor
        Behavior on width { NumberAnimation { duration: 350; easing.type: Easing.OutCubic } }
        Behavior on color { ColorAnimation { duration: 200 } }
    }
}
