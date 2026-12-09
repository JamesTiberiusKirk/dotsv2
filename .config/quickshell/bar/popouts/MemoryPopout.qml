import Quickshell
import Quickshell.Io
import Quickshell.Wayland
import Quickshell.Hyprland
import Quickshell.Services.SystemTray
import Quickshell.Services.Pipewire
import Quickshell.Services.UPower
import Quickshell.Networking
import Quickshell.Bluetooth
import Quickshell.Widgets
import QtQuick
import QtQuick.Controls
import QtQuick.Shapes
import QtQuick.Layouts
import "../../common"

// ---- memory panel (click the memory cell) ----
// Used, cache and free as one bar, swap, and what is holding the memory.
// Cache counts as available: the kernel gives it back when a program asks.
Popout {
    id: memPopout

    panelName: "memory"
    implicitWidth: 340
    rowSpacing: 8

    property bool held: false
    function hold(want) {
        if (want === held) return;
        held = want;
        Sys.memDetail += want ? 1 : -1;
    }
    onOpenChanged: hold(open)
    Component.onDestruction: hold(false)

    readonly property real total: Math.max(1, Sys.memTotalKb)

    component Sep: Rectangle {
        width: memPopout.contentWidth; height: 1
        color: Theme.islandBorder
    }
    component SectionHead: Text {
        font.family: Theme.font; font.pixelSize: 10
        color: Theme.text
    }
    component LegendItem: Item {
        id: li
        property color swatch
        property string word
        property string amount
        width: memPopout.contentWidth / 3
        height: 14
        Rectangle {
            id: sq
            width: 6; height: 6
            color: li.swatch
            anchors.verticalCenter: parent.verticalCenter
        }
        Text {
            id: lw
            anchors { left: sq.right; leftMargin: 5; verticalCenter: parent.verticalCenter }
            text: li.word
            font.family: Theme.font; font.pixelSize: 10
            color: Theme.text
        }
        Text {
            anchors { left: lw.right; leftMargin: 5; verticalCenter: parent.verticalCenter }
            text: li.amount
            font.family: Theme.font; font.pixelSize: 10
            color: Theme.bright
        }
    }

    // only for its colour rule, so the hero number and the bar agree
    Meter { id: usedLevel; visible: false; frac: Sys.memUsed }

    // ---- hero ----
    Item {
        width: memPopout.contentWidth
        height: 24
        Text {
            id: heroUsed
            anchors.verticalCenter: parent.verticalCenter
            text: Sys.sizeText(Sys.memUsedKb)
            font.family: Theme.font; font.pixelSize: 17
            color: usedLevel.shown > 0.75 ? usedLevel.levelColor : Theme.bright
        }
        Text {
            anchors { left: heroUsed.right; leftMargin: 6; baseline: heroUsed.baseline }
            text: "of " + Sys.sizeText(Sys.memTotalKb)
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.text
        }
        Text {
            id: availWord
            anchors { right: parent.right; baseline: heroUsed.baseline }
            text: " available"
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.text
        }
        Text {
            anchors { right: availWord.left; baseline: heroUsed.baseline }
            text: Sys.sizeText(Sys.memTotalKb - Sys.memUsedKb)
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.bright
        }
    }

    // ---- used / cache / free ----
    // Built from opaque layers instead of a mask or alpha: the track is
    // opaque, so cache is the accent tinted over it and the layers can overlap
    // freely. Each segment is a rounded rect with a square patch over its
    // right end, so only the bar's own ends are round.
    readonly property color cacheColor: Qt.tint(Theme.track, Qt.rgba(Theme.accent.r, Theme.accent.g, Theme.accent.b, 0.35))
    Item {
        id: segBar
        width: memPopout.contentWidth
        height: 8
        readonly property real usedW: width * Math.min(1, Sys.memUsedKb / memPopout.total)
        readonly property real cacheEnd: Math.min(width, usedW + width * Math.min(1, Sys.memCacheKb / memPopout.total))
        property real usedAnim: usedW
        property real cacheAnim: cacheEnd
        Behavior on usedAnim { NumberAnimation { duration: 350; easing.type: Easing.OutCubic } }
        Behavior on cacheAnim { NumberAnimation { duration: 350; easing.type: Easing.OutCubic } }

        component Seg: Item {
            id: seg
            property real end
            property color fill
            anchors.fill: parent
            Rectangle { width: seg.end; height: parent.height; radius: 4; color: seg.fill }
            Rectangle {
                x: Math.max(4, seg.end - 4)
                width: Math.max(0, Math.min(seg.end, segBar.width - 4) - x)
                height: parent.height
                color: seg.fill
            }
        }
        Rectangle { anchors.fill: parent; radius: 4; color: Theme.track }
        Seg { end: segBar.cacheAnim; fill: memPopout.cacheColor }
        Seg { end: segBar.usedAnim; fill: usedLevel.levelColor }
    }
    Item {
        width: memPopout.contentWidth
        height: 14
        LegendItem { x: 0; swatch: usedLevel.levelColor; word: "used"; amount: Sys.sizeText(Sys.memUsedKb) }
        LegendItem {
            x: parent.width / 3
            swatch: memPopout.cacheColor
            word: "cache"; amount: Sys.sizeText(Sys.memCacheKb)
        }
        LegendItem { x: parent.width * 2 / 3; swatch: Theme.track; word: "free"; amount: Sys.sizeText(Sys.memFreeKb) }
    }

    // ---- swap ----
    Sep { visible: Sys.swapText !== "" }
    MeterRow {
        visible: Sys.swapText !== ""
        label: "swap"
        frac: Sys.swapUsed
        value: Sys.swapText
    }

    // ---- top memory ----
    Sep {}
    SectionHead { text: "top memory" }
    Column {
        width: memPopout.contentWidth
        spacing: 4
        Repeater {
            model: 5
            MeterRow {
                required property int index
                readonly property var p: Sys.topMem[index] ?? null
                placeholder: p === null
                icon: p ? bar.procIcon(p.name) : ""
                label: p ? p.name : ""
                frac: p ? p.kb / Math.max(1, Sys.topMem[0].kb) : 0
                level: false
                value: p ? Sys.sizeText(p.kb) : ""
            }
        }
    }
}
