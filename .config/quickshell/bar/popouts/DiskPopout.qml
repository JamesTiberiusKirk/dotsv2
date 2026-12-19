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

// ---- disk panel (click the disk cell) ----
// Free space on /, the other drives, read and write speed, ssd temperature.
Popout {
    id: diskPopout

    panelName: "disk"
    implicitWidth: 340
    rowSpacing: 8

    property bool held: false
    function hold(want) {
        if (want === held) return;
        held = want;
        const d = want ? 1 : -1;
        Sys.diskDetail += d;
        Sys.storageWanted += d;
        Sys.sensorsWanted += d;
    }
    onOpenChanged: { hold(open); if (open) refreshAgo(); }
    Component.onDestruction: hold(false)

    readonly property var rootFs: Sys.filesystems.find(f => f.mount === "/") ?? null
    readonly property var others: Sys.filesystems.filter(f => f.mount !== "/")
    readonly property var ssd: Sys.temps.find(t => t.kind === "ssd") ?? null

    // The bars compare against a peak that jumps up at once and sinks back
    // slowly, so they stay readable after a burst.
    readonly property real peakBase: 10 * 1048576
    property real peak: peakBase
    // one scale for both rows, so 36 against 200 reads as shorter
    readonly property real peakShared: Math.max(peak, Sys.diskRead, Sys.diskWrite)
    function bump() { peak = peakShared; }
    Connections {
        target: Sys
        function onDiskReadChanged() { diskPopout.bump(); }
        function onDiskWriteChanged() { diskPopout.bump(); }
    }
    Timer {
        interval: 2000; repeat: true; running: diskPopout.open
        onTriggered: diskPopout.peak = Math.max(diskPopout.peakBase, diskPopout.peak * 0.9, Sys.diskRead, Sys.diskWrite)
    }

    // at most three significant digits: "1.2 MB/s", "340 KB/s"
    function rate(b) {
        if (!(b >= 1)) return "0";
        const u = ["B", "KB", "MB", "GB"];
        let v = b, i = 0;
        while (v >= 999.5 && i < 3) { v /= 1024; i++; }
        return (v >= 9.95 ? Math.round(v) : v.toFixed(1)) + " " + u[i] + "/s";
    }
    // the first 7 rows and the rest summed, so the list never passes 8
    readonly property var usageRows: {
        const r = Sys.diskUsage;
        return r.length <= 8 ? r : r.slice(0, 7).concat([{ name: "everything else", kb: r.slice(7).reduce((a, x) => a + x.kb, 0) }]);
    }
    // not a binding on the clock: it is worked out on open and when the data changes
    property string ago: ""
    function refreshAgo() {
        const m = Math.max(0, Math.round((Date.now() / 1000 - Sys.diskUsageAt) / 60));
        ago = m < 2 ? "just now" : m < 60 ? m + " min ago" : m < 2880 ? Math.floor(m / 60) + "h ago" : Math.floor(m / 1440) + " days ago";
    }
    Connections {
        target: Sys
        function onDiskUsageAtChanged() { diskPopout.refreshAgo(); }
    }
    Component.onCompleted: refreshAgo()

    // the cron job behind the numbers: tap the "measured" line to run it now
    readonly property var scanJob: Jobs.jobs.find(j => j.name === "disk-usage") ?? null
    readonly property bool scanning: !!Jobs.pending["disk-usage"] || (scanJob !== null && scanJob.status === "running")

    function tempColor(t) { return t.c > t.max * 0.95 ? Theme.urgent : t.c > t.max * 0.8 ? Theme.warn : Theme.bright; }

    component Sep: Rectangle {
        width: diskPopout.contentWidth; height: 1
        color: Theme.islandBorder
    }
    component SectionHead: Text {
        font.family: Theme.font; font.pixelSize: 10
        color: Theme.text
    }

    // ---- hero ----
    Item {
        width: diskPopout.contentWidth
        height: 24
        Text {
            id: heroFree
            anchors.verticalCenter: parent.verticalCenter
            text: Sys.diskFree
            font.family: Theme.font; font.pixelSize: 17
            color: rootBar.shown > 0.75 ? rootBar.levelColor : Theme.bright
        }
        Text {
            anchors { left: heroFree.right; leftMargin: 6; baseline: heroFree.baseline }
            text: "free"
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.text
        }
        Text {
            id: ofSize
            visible: diskPopout.rootFs !== null
            anchors { right: parent.right; baseline: heroFree.baseline }
            text: diskPopout.rootFs ? " of " + diskPopout.rootFs.size + " used" : ""
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.text
        }
        Text {
            visible: diskPopout.rootFs !== null
            anchors { right: ofSize.left; baseline: heroFree.baseline }
            text: diskPopout.rootFs ? diskPopout.rootFs.used : ""
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.bright
        }
    }
    Meter {
        id: rootBar
        width: diskPopout.contentWidth
        height: 8; radius: 4
        frac: Sys.diskUsed
    }

    // ---- what is using it ----
    // From the disk-usage cron job: sizing takes minutes and needs root, so
    // this shows the saved result and says how old it is.
    Column {
        width: diskPopout.contentWidth
        spacing: 4
        SectionHead { text: "what's using it"; topPadding: 4; bottomPadding: 2 }
        Text {
            visible: Sys.diskUsageAt === 0
            width: parent.width
            wrapMode: Text.WordWrap
            text: "not measured yet. the first run happens within the hour."
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.text
        }
        Repeater {
            model: diskPopout.usageRows.length
            Column {
                id: usageItem
                required property int index
                readonly property var u: diskPopout.usageRows[index] ?? { name: "", kb: 0, detail: "" }
                width: parent.width
                spacing: 1
                MeterRow {
                    label: usageItem.u.name
                    frac: Math.min(1, usageItem.u.kb / Math.max(1, Sys.diskUsage[0].kb))
                    level: false
                    value: Sys.sizeText(usageItem.u.kb)
                    valueWidth: 64
                }
                Text {
                    visible: !!usageItem.u.detail
                    width: parent.width
                    elide: Text.ElideRight
                    text: usageItem.u.detail ?? ""
                    font.family: Theme.font; font.pixelSize: 10
                    color: Theme.dim
                }
            }
        }
        Text {
            visible: Sys.diskUsageAt > 0
            topPadding: 2
            text: diskPopout.scanning ? "scanning, takes about 10 minutes"
                : "measured " + diskPopout.ago + (diskPopout.scanJob ? " · tap to rescan" : "")
            font.family: Theme.font; font.pixelSize: 10
            color: Theme.text
            MouseArea {
                anchors.fill: parent
                enabled: diskPopout.scanJob !== null && !diskPopout.scanning
                onClicked: Jobs.runNow(diskPopout.scanJob)
            }
        }
    }

    // ---- other drives ----
    Sep { visible: diskPopout.others.length > 0 }
    Column {
        width: diskPopout.contentWidth
        spacing: 4
        visible: diskPopout.others.length > 0
        SectionHead { text: "other drives"; bottomPadding: 2 }
        Repeater {
            model: diskPopout.others.length
            MeterRow {
                required property int index
                readonly property var f: diskPopout.others[index] ?? { mount: "", pct: 0, avail: "" }
                label: f.mount
                frac: f.pct / 100
                value: f.avail + " free"
                valueWidth: 64
            }
        }
    }

    // ---- activity ----
    Sep {}
    SectionHead { text: "activity" }
    Column {
        width: diskPopout.contentWidth
        spacing: 4
        MeterRow {
            label: "reading"
            frac: Math.min(1, Sys.diskRead / diskPopout.peakShared)
            level: false
            value: diskPopout.rate(Sys.diskRead)
            valueWidth: 64
        }
        MeterRow {
            label: "writing"
            frac: Math.min(1, Sys.diskWrite / diskPopout.peakShared)
            level: false
            value: diskPopout.rate(Sys.diskWrite)
            valueWidth: 64
        }
    }

    // ---- ssd temperature ----
    Sep { visible: diskPopout.ssd !== null }
    MeterRow {
        visible: diskPopout.ssd !== null
        label: "ssd temperature"
        value: diskPopout.ssd ? Math.round(diskPopout.ssd.c) + "°C" : ""
        valueColor: diskPopout.ssd ? diskPopout.tempColor(diskPopout.ssd) : Theme.bright
        valueWidth: 64
    }
}
