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

// ---- cpu panel (click the cpu cell) ----
// Total load, one bar per core, temperature and fans, then what is using it.
// Every list has a fixed number of rows (placeholders fill the gaps), so the
// card keeps its height while the numbers tick.
Popout {
    id: cpuPopout

    panelName: "cpu"
    implicitWidth: 340
    rowSpacing: 8

    // Sys polls the detail only while a page holds these (see Sys.cpuDetail)
    property bool held: false
    function hold(want) {
        if (want === held) return;
        held = want;
        Sys.cpuDetail += want ? 1 : -1;
        Sys.sensorsWanted += want ? 1 : -1;
    }
    onOpenChanged: hold(open)
    Component.onDestruction: hold(false)

    function lvl(f) { return f > 0.9 ? Theme.urgent : f > 0.75 ? Theme.warn : Theme.accent; }
    // hero numbers stay bright until something is wrong
    function heroColor(f) { return f > 0.75 ? lvl(f) : Theme.bright; }
    // against the chip's own limit, not 75/90: a CPU at 80 of 100 is fine
    function tempColor(t) { return t.c > t.max * 0.95 ? Theme.urgent : t.c > t.max * 0.8 ? Theme.warn : Theme.bright; }

    readonly property var cpuTemp: Sys.temps.find(t => t.kind === "cpu") ?? null
    readonly property var fanList: Sys.fans.slice(0, 2)
    readonly property real busiest: Sys.cores.length > 0 ? Math.max(...Sys.cores) : 0

    component Sep: Rectangle {
        width: cpuPopout.contentWidth; height: 1
        color: Theme.islandBorder
    }
    component SectionHead: Text {
        font.family: Theme.font; font.pixelSize: 10
        color: Theme.text
    }

    // ---- hero ----
    Item {
        width: cpuPopout.contentWidth
        height: 24
        Text {
            id: heroPct
            anchors.verticalCenter: parent.verticalCenter
            text: Math.round(Sys.cpu * 100) + "%"
            font.family: Theme.font; font.pixelSize: 17
            color: cpuPopout.heroColor(Sys.cpu)
        }
        Text {
            id: loadVal
            visible: Sys.loadText !== ""
            anchors { right: parent.right; baseline: heroPct.baseline }
            text: Sys.loadText
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.bright
        }
        Text {
            visible: Sys.loadText !== ""
            anchors { right: loadVal.left; rightMargin: 6; baseline: heroPct.baseline }
            text: "load"
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.text
        }
    }

    // ---- core strip ----
    // Bar edges are rounded from the exact fractional position, so the widths
    // differ by at most a pixel and the last bar ends on the right edge.
    Item {
        id: strip
        width: cpuPopout.contentWidth
        height: 36
        readonly property int n: Sys.cores.length
        readonly property int gap: n > 32 ? 1 : n > 16 ? 2 : 3
        readonly property real pitch: n > 0 ? (width + gap) / n : 0

        // before the first reading: the empty track, so the card does not grow
        Rectangle {
            visible: strip.n === 0
            anchors.fill: parent
            radius: 2
            color: Qt.alpha(Theme.track, 0.45)
        }
        Repeater {
            // a count, not the array: the delegates must survive each tick for the heights to glide
            model: strip.n
            Rectangle {
                required property int index
                readonly property real load: Sys.cores[index] ?? 0
                x: Math.round(index * strip.pitch)
                width: Math.round((index + 1) * strip.pitch) - strip.gap - x
                height: strip.height
                radius: 2
                color: Qt.alpha(Theme.track, 0.45)
                Rectangle {
                    anchors.bottom: parent.bottom
                    width: parent.width
                    height: Math.max(2, parent.height * parent.load)
                    radius: 2
                    color: cpuPopout.lvl(parent.load)
                    Behavior on height { NumberAnimation { duration: 350; easing.type: Easing.OutCubic } }
                    Behavior on color { ColorAnimation { duration: 200 } }
                }
            }
        }
    }
    Item {
        width: cpuPopout.contentWidth
        height: 12
        Text {
            text: Sys.cores.length > 0 ? Sys.cores.length + " cores" : ""
            font.family: Theme.font; font.pixelSize: 10
            color: Theme.text
        }
        Text {
            anchors.right: parent.right
            text: Sys.cores.length > 0 ? "busiest " + Math.round(cpuPopout.busiest * 100) + "%" : ""
            font.family: Theme.font; font.pixelSize: 10
            color: Theme.text
        }
    }

    // ---- temperature and fans ----
    Sep { visible: sensors.visible }
    Column {
        id: sensors
        width: cpuPopout.contentWidth
        spacing: 4
        visible: cpuPopout.cpuTemp !== null || cpuPopout.fanList.length > 0
        MeterRow {
            visible: cpuPopout.cpuTemp !== null
            label: "temperature"
            value: cpuPopout.cpuTemp ? Math.round(cpuPopout.cpuTemp.c) + "°C" : ""
            valueColor: cpuPopout.cpuTemp ? cpuPopout.tempColor(cpuPopout.cpuTemp) : Theme.bright
        }
        Repeater {
            model: cpuPopout.fanList.length
            MeterRow {
                required property int index
                readonly property var f: cpuPopout.fanList[index] ?? { name: "", rpm: 0 }
                label: cpuPopout.fanList.length > 1 ? f.name : "fan"
                value: f.rpm > 0 ? f.rpm + " rpm" : "off"
            }
        }
    }

    // ---- top cpu ----
    Sep {}
    SectionHead { text: "top cpu" }
    Column {
        width: cpuPopout.contentWidth
        spacing: 4
        Repeater {
            model: 5
            MeterRow {
                required property int index
                readonly property var p: Sys.topCpu[index] ?? null
                placeholder: p === null
                icon: p ? bar.procIcon(p.name) : ""
                label: p ? p.name : ""
                frac: p ? p.pct / Math.max(1, Sys.topCpu[0].pct) : 0
                level: false
                // share of the whole machine, so the rows add up to the hero; Sys.topCpu stays in top's unit
                value: p ? (p.pct / Math.max(1, Sys.cores.length)).toFixed(1) + "%" : ""
            }
        }
    }
}
