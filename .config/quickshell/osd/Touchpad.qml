import Quickshell
import Quickshell.Wayland
import QtQuick
import "../common"

// Bottom screen (eDP-2) touchpad mode, two windows per panel.
// Touchpad mode on: a black input-only layer. Black OLED pixels are off and a
// static surface never repaints; it draws only the touch area outline and the
// exit icon. Anchors stay fixed and only `visible` flips, since changing anchors
// on a mapped layer crashed Hyprland. archangel grabs the panel, so no touches reach it.
// Touchpad mode off: a small enter button in the bottom right corner.
Scope {
    readonly property var bottomScreens: Quickshell.screens.filter(s => s.name === "eDP-2")

    Variants {
        model: bottomScreens

        PanelWindow {
            required property var modelData

            screen: modelData
            anchors { top: true; bottom: true; left: true; right: true }
            exclusionMode: ExclusionMode.Ignore
            color: "black"
            visible: Sys.touchpad
            WlrLayershell.layer: WlrLayer.Overlay
            WlrLayershell.namespace: "quickshell-touchpad"
            WlrLayershell.keyboardFocus: WlrKeyboardFocus.None

            Rectangle {
                readonly property var tz: Sys.touchZones
                x: tz[0] * parent.width
                y: tz[1] * parent.height
                width: tz[2] * parent.width
                height: tz[3] * parent.height
                color: "transparent"
                border.color: "#5a5a5a"
                border.width: 2
                radius: 24
            }
            Icon {
                readonly property var tz: Sys.touchZones
                name: "close"
                size: 28
                color: "#5a5a5a"
                x: (tz[4] + tz[6] / 2) * parent.width - width / 2
                y: (tz[5] + tz[7] / 2) * parent.height - height / 2
            }
        }
    }

    Variants {
        model: bottomScreens

        PanelWindow {
            required property var modelData
            screen: modelData
            anchors { bottom: true; right: true }
            margins { bottom: Theme.frameT + 8; right: Theme.frameT + 8 }
            implicitWidth: 56
            implicitHeight: 56
            exclusionMode: ExclusionMode.Ignore
            color: "transparent"
            visible: Sys.isDuo && !Sys.touchpad && !ShellState.lcars
            WlrLayershell.layer: WlrLayer.Top
            WlrLayershell.namespace: "quickshell-touchpad-enter"
            WlrLayershell.keyboardFocus: WlrKeyboardFocus.None

            Rectangle {
                anchors.fill: parent
                radius: 14
                color: area.pressed ? Theme.accent : Theme.surface
                opacity: 0.85
                Icon {
                    anchors.centerIn: parent
                    name: "mouse"
                    size: 24
                    color: area.pressed ? Theme.accentText : Theme.text
                }
            }
            MouseArea {
                id: area
                anchors.fill: parent
                // clicked, so on release: archangel grabs the panel on enter, and
                // a finger still down would never be seen lifting
                onClicked: Sys.setTouchpad(true)
            }
        }
    }
}
