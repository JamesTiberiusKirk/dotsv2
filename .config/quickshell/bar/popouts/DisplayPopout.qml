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

// ---- display panel (click the backlight cell) ----
// Built from what the machine actually has: one slider per DRM
// backlight, the sync lock only when there are two to lock, and the
// Duo-only rows only on the Duo. A desktop has no backlights at all:
// the screen tab is then just night light, plus idle and monitors.
Popout {
    id: displayPopout

    panelName: "display"
    implicitWidth: 280
    rowSpacing: 10
    tabs: ["screen", "idle", "monitors"]
    onOpenChanged: Sys.panelPopout = open

    // Generalised out of the brightness slider so the
    // night-light temperature could reuse it: same drag
    // ownership, same 50ms write throttle, different range
    // and a caller-supplied commit.


    // Per-output scale as preset pills. 1.6 is in the list
    // because Hyprland coerces to it: a scale that would
    // give a non-integer logical size is refused and the
    // nearest workable one used instead, so 1.5 on a
    // 2560-wide panel comes back 1.6. Without the pill the
    // row would show nothing selected after a legal click.
    component ScaleRow: Item {
        id: sr
        property string name
        // resolution and refresh rate in use, right of the name
        property string info: ""
        property real scale: 1
        readonly property var presets: [1, 1.25, 1.5, 1.6, 2, 3]
        // Local echo of the click, the same trick
        // ValueSlider plays with `shown`. The probe pushes
        // the compositor's real answer back through `scale`
        // (Sys.monScales, not Sys.monitors, so this delegate
        // survives it), which is how a coerced value corrects.
        property real shown: 0
        // Keyboard cursor. Every applied scale is a modeset,
        // so stepping only moves this; Return applies it.
        property real pick: 0
        onScaleChanged: { shown = scale; pick = scale; }
        Component.onCompleted: { shown = scale; pick = scale; }
        onActiveFocusChanged: if (!activeFocus) pick = shown

        width: displayPopout.contentWidth
        // two lines, always: name and mode on top, the pills under them. The
        // mode arrives with the first probe and must not grow the row.
        height: 36
        // arrows / h / l move the cursor, matching the sliders
        // and the idle steppers. Nearest-first, since the
        // live scale need not be one of ours.
        activeFocusOnTab: true
        Keys.onLeftPressed: sr.hstep(-1)
        Keys.onRightPressed: sr.hstep(1)
        Keys.onReturnPressed: event => { if (!event.isAutoRepeat) sr.apply(sr.pick); }
        Keys.onEnterPressed: event => { if (!event.isAutoRepeat) sr.apply(sr.pick); }
        function hstep(d) {
            let i = 0;
            for (let k = 1; k < sr.presets.length; k++)
                if (Math.abs(sr.presets[k] - sr.pick) < Math.abs(sr.presets[i] - sr.pick)) i = k;
            sr.pick = sr.presets[Math.max(0, Math.min(sr.presets.length - 1, i + d))];
        }
        function apply(s) {
            sr.pick = s;
            if (Math.abs(s - sr.shown) < 0.01) return;
            sr.shown = s;
            Sys.setScale(sr.name, s);
        }

        Rectangle {
            anchors { fill: parent; margins: -3 }
            radius: 5
            color: sr.activeFocus ? Theme.track : "transparent"
        }
        Text {
            id: srName
            text: sr.name
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.bright
        }
        Text {
            anchors { right: parent.right; baseline: srName.baseline }
            text: sr.info
            font.family: Theme.font; font.pixelSize: 10
            color: Theme.text
        }
        Row {
            anchors { right: parent.right; bottom: parent.bottom }
            spacing: 4
            Repeater {
                model: sr.presets
                Rectangle {
                    required property var modelData
                    // hyprctl reports 1.5 as 1.50; compare loosely
                    readonly property bool on: Math.abs(modelData - sr.shown) < 0.01
                    width: pill.width + 10; height: 16; radius: 4
                    color: on ? Theme.accent
                         : (pillArea.containsMouse ? Theme.track : "transparent")
                    // keyboard cursor ring, only while the row has focus
                    border.width: sr.activeFocus && Math.abs(modelData - sr.pick) < 0.01 ? 1 : 0
                    border.color: Theme.bright
                    Text {
                        id: pill
                        anchors.centerIn: parent
                        text: String(modelData)
                        font.family: Theme.font; font.pixelSize: 10
                        color: parent.on ? Theme.accentText : Theme.dim
                    }
                    MouseArea {
                        id: pillArea
                        anchors.fill: parent
                        hoverEnabled: true
                        onClicked: sr.apply(modelData)
                    }
                }
            }
        }
    }

    // Which machine a monitor shows (KVM), as one pill per host, the lit
    // one being the host on screen now. Modelled on ScaleRow: same pills,
    // same colours, same keyboard cursor (arrows / h / l move it, Return
    // applies). `hosts` is the structure (Sys.inputHosts, changes only on
    // hotplug or config change) and `current` the live answer (Sys.inputNow);
    // Sys.setInput echoes a click into `current` at once, so the pill lights
    // without any local copy here. A current of "?" matches no pill.
    component SourceRow: Item {
        id: src
        property string name
        property var hosts: []
        property string current: ""
        signal picked(string host)
        property string pick: ""
        onCurrentChanged: pick = current
        Component.onCompleted: pick = current
        onActiveFocusChanged: if (!activeFocus) pick = current

        width: displayPopout.contentWidth
        height: 20
        activeFocusOnTab: true
        Keys.onLeftPressed: src.hstep(-1)
        Keys.onRightPressed: src.hstep(1)
        Keys.onReturnPressed: event => { if (!event.isAutoRepeat) src.apply(src.pick); }
        Keys.onEnterPressed: event => { if (!event.isAutoRepeat) src.apply(src.pick); }
        function hstep(d) {
            if (src.hosts.length === 0) return;
            let i = src.hosts.indexOf(src.pick);
            if (i < 0) i = d > 0 ? -1 : src.hosts.length;
            src.pick = src.hosts[Math.max(0, Math.min(src.hosts.length - 1, i + d))];
        }
        function apply(h) {
            src.pick = h;
            if (h === src.current) return;
            src.picked(h);
        }

        Rectangle {
            anchors { fill: parent; margins: -3 }
            radius: 5
            color: src.activeFocus ? Theme.track : "transparent"
        }
        Text {
            text: src.name
            anchors.verticalCenter: parent.verticalCenter
            font.family: Theme.font; font.pixelSize: 11
            color: Theme.text
        }
        Row {
            anchors { right: parent.right; verticalCenter: parent.verticalCenter }
            spacing: 4
            Repeater {
                model: src.hosts
                Rectangle {
                    required property var modelData
                    readonly property bool on: modelData === src.current
                    width: pill.width + 10; height: 16; radius: 4
                    color: on ? Theme.accent
                         : (pillArea.containsMouse ? Theme.track : "transparent")
                    border.width: src.activeFocus && modelData === src.pick ? 1 : 0
                    border.color: Theme.bright
                    Text {
                        id: pill
                        anchors.centerIn: parent
                        text: Sys.inputLabel(modelData)
                        font.family: Theme.font; font.pixelSize: 10
                        color: parent.on ? Theme.accentText : Theme.dim
                    }
                    MouseArea {
                        id: pillArea
                        anchors.fill: parent
                        hoverEnabled: true
                        onClicked: src.apply(modelData)
                    }
                }
            }
        }
    }

    Column {
        visible: displayPopout.currentTab === "screen"
        width: displayPopout.contentWidth
        spacing: 10

        Repeater {
            model: Sys.brightnessRows
            ValueSlider {
                label: modelData.label
                value: Sys.brightnessPct[modelData.name] ?? modelData.pct
                // never 0: a panel driven fully dark is
                // indistinguishable from one that died
                minValue: 1
                off: modelData.off
                onCommit: v => Sys.setBrightness(modelData.name, v)
            }
        }

        // nothing to lock together with a single controllable display
        ToggleRow {
            visible: Sys.hostDaemon && (Sys.backlights.length + Sys.externals.length) > 1
            label: "lock together"
            checked: Sys.brightnessSync
            onToggled: v => Sys.setBrightnessSync(v)
        }

        // ---- night light ----
        // Above the Duo rows: it applies to every host, and the
        // temperature belongs next to brightness.
        Rectangle {
            // no brightness rows above it (desktop): nothing to divide from
            visible: Sys.brightnessRows.length > 0
            width: displayPopout.contentWidth; height: 1
            color: Theme.islandBorder
        }
        ToggleRow {
            label: "night light"
            checked: Sys.nightLight
            onToggled: v => Sys.setNightLight(v)
        }
        ValueSlider {
            label: "temperature"
            value: Sys.nightTemp
            minValue: 2500   // heavy amber
            maxValue: 6500   // neutral daylight, no visible shift
            suffix: "K"
            onCommit: v => Sys.setNightTemp(v)
        }
    }

    // ---- idle ladder (hypridle) ----
    // One row per stage: label, 5-min-grid stepper, enable
    // switch. Stepping a disabled stage re-enables it
    // (matching the script: `set` implies on). "keep
    // awake" drops all the timeouts — the ladder greys.
    component StepBtn: Rectangle {
        id: sb
        property string glyph
        signal clicked
        width: 16; height: 16; radius: 4
        anchors.verticalCenter: parent.verticalCenter
        color: sbArea.containsMouse ? Theme.track : "transparent"
        Text {
            anchors.centerIn: parent
            text: sb.glyph
            font.family: Theme.font; font.pixelSize: 12
            color: Theme.text
        }
        MouseArea {
            id: sbArea
            anchors.fill: parent
            hoverEnabled: true
            onClicked: sb.clicked()
        }
    }
    component IdleRow: Item {
        id: ir
        property string label
        property int minutes
        property bool on
        // the sleep timer reuses this row: own grid/range, never greyed
        property int grid: 5
        property int maxMinutes: 180
        property bool live: Sys.idleRunning && !Sys.idleAwake
        signal toggled(bool v)
        signal setMinutes(int m)

        width: displayPopout.contentWidth
        height: 20
        opacity: ir.live ? 1 : 0.4
        // Return is the switch, arrows / h / l are the steppers
        activeFocusOnTab: true
        Keys.onReturnPressed: ir.toggled(!ir.on)
        Keys.onLeftPressed: ir.hstep(-1)
        Keys.onRightPressed: ir.hstep(1)
        // snap to the grid rather than ±grid, so the 1-min
        // floor doesn't knock every later step off it (1→6→11)
        function hstep(d) {
            const m = ir.minutes, g = ir.grid;
            const v = d > 0 ? (Math.floor(m / g) + 1) * g : (Math.ceil(m / g) - 1) * g;
            ir.setMinutes(Math.max(1, Math.min(ir.maxMinutes, v)));
        }

        Rectangle {
            anchors { fill: parent; margins: -3 }
            radius: 5
            color: ir.activeFocus ? Theme.track : "transparent"
        }
        Text {
            text: ir.label
            anchors.verticalCenter: parent.verticalCenter
            font.family: Theme.font; font.pixelSize: 11
            color: ir.on ? Theme.text : Theme.dim
        }
        Row {
            anchors { right: parent.right; verticalCenter: parent.verticalCenter }
            spacing: 6

            StepBtn {
                glyph: "−"
                onClicked: ir.hstep(-1)
            }
            Text {
                // fixed width so +/- don't shift as digits change
                width: 44
                horizontalAlignment: Text.AlignHCenter
                anchors.verticalCenter: parent.verticalCenter
                text: ir.minutes < 60 ? ir.minutes + " min"
                    : Math.floor(ir.minutes / 60) + "h" + (ir.minutes % 60 ? " " + ir.minutes % 60 + "m" : "")
                font.family: Theme.font; font.pixelSize: 11
                color: ir.on ? Theme.text : Theme.dim
            }
            StepBtn {
                glyph: "+"
                onClicked: ir.hstep(1)
            }
            // same switch as ToggleRow, its own hit area
            Rectangle {
                anchors.verticalCenter: parent.verticalCenter
                width: 30; height: 16; radius: 8
                color: ir.on ? Theme.accent : Theme.track
                Behavior on color { ColorAnimation { duration: 120 } }
                Rectangle {
                    x: ir.on ? parent.width - width - 2 : 2
                    anchors.verticalCenter: parent.verticalCenter
                    width: 12; height: 12; radius: 6
                    color: ir.on ? Theme.accentText : Theme.bright
                    Behavior on x { NumberAnimation { duration: 120; easing.type: Easing.OutCubic } }
                }
                MouseArea {
                    anchors.fill: parent
                    onClicked: ir.toggled(!ir.on)
                }
            }
        }
    }

    Rectangle {
        width: displayPopout.contentWidth; height: 1
        color: Theme.islandBorder
    }
    Column {
        visible: displayPopout.currentTab === "idle"
        width: displayPopout.contentWidth
        spacing: 10

        ToggleRow {
            label: "keep awake"
            checked: Sys.idleAwake
            onToggled: v => Sys.setIdleAwake(v)
        }
        IdleRow {
            label: "lock"
            minutes: Sys.idleLock; on: Sys.idleLockOn
            onToggled: v => Sys.setIdleStage("lock", v)
            onSetMinutes: m => Sys.setIdleMinutes("lock", m)
        }
        IdleRow {
            label: "screen off"
            minutes: Sys.idleScreen; on: Sys.idleScreenOn
            onToggled: v => Sys.setIdleStage("screen", v)
            onSetMinutes: m => Sys.setIdleMinutes("screen", m)
        }
        IdleRow {
            label: "suspend"
            minutes: Sys.idleSuspend; on: Sys.idleSuspendOn
            onToggled: v => Sys.setIdleStage("suspend", v)
            onSetMinutes: m => Sys.setIdleMinutes("suspend", m)
        }

        // ---- one-shot sleep timer ----
        // While running the stepper shows (and steps from) the
        // time left, and a step restarts it; while off a step
        // only presets it, the switch starts it.
        Rectangle {
            width: displayPopout.contentWidth; height: 1
            color: Theme.islandBorder
        }
        IdleRow {
            label: "sleep timer"
            grid: 15; maxMinutes: 480; live: true
            on: Sys.sleepTimerLeft > 0
            minutes: on ? Math.ceil(Sys.sleepTimerLeft / 60) : Sys.sleepTimerMin
            onToggled: v => v ? Sys.setSleepTimer(minutes, Sys.sleepTimerAction) : Sys.cancelSleepTimer()
            onSetMinutes: m => on ? Sys.setSleepTimer(m, Sys.sleepTimerAction) : Sys.sleepTimerMin = m
        }
        Item {
            width: displayPopout.contentWidth
            height: 16
            Text {
                text: "then"
                anchors.verticalCenter: parent.verticalCenter
                font.family: Theme.font; font.pixelSize: 11
                color: Theme.dim
            }
            Row {
                anchors { right: parent.right; verticalCenter: parent.verticalCenter }
                spacing: 4
                Repeater {
                    model: ["suspend", "hibernate"]
                    Rectangle {
                        required property string modelData
                        readonly property bool on: Sys.sleepTimerAction === modelData
                        width: actLabel.width + 10; height: 16; radius: 4
                        color: on ? Theme.accent
                             : (actArea.containsMouse ? Theme.track : "transparent")
                        Text {
                            id: actLabel
                            anchors.centerIn: parent
                            text: modelData
                            font.family: Theme.font; font.pixelSize: 10
                            color: parent.on ? Theme.accentText : Theme.dim
                        }
                        MouseArea {
                            id: actArea
                            anchors.fill: parent
                            hoverEnabled: true
                            // switching while running restarts with the time left
                            onClicked: Sys.sleepTimerLeft > 0
                                ? Sys.setSleepTimer(Math.ceil(Sys.sleepTimerLeft / 60), modelData)
                                : Sys.sleepTimerAction = modelData
                        }
                    }
                }
            }
        }
    }


    Column {
        visible: displayPopout.currentTab === "monitors"
        width: displayPopout.contentWidth
        spacing: 10

        Repeater {
            model: Sys.monitors
            Column {
                required property string modelData
                required property int index
                width: displayPopout.contentWidth
                spacing: 6
                // a rule between screens, with the same air below it as above
                // (4 here + the 6 of this column = the 10 of the outer one)
                Item {
                    visible: index > 0
                    width: parent.width; height: 5
                    Rectangle { width: parent.width; height: 1; color: Theme.islandBorder }
                }
                ScaleRow {
                    name: modelData
                    info: Sys.monInfo[modelData] ?? ""
                    scale: Sys.monScales[modelData] ?? 1
                }
                SourceRow {
                    visible: hosts.length > 0
                    hosts: Sys.inputHosts[modelData] ?? []
                    current: Sys.inputNow[modelData] ?? ""
                    onPicked: h => Sys.setInput(modelData, h)
                }
            }
        }

        Rectangle {
            visible: Sys.hasInputs
            width: displayPopout.contentWidth; height: 1
            color: Theme.islandBorder
        }
        // every monitor at once: lit only when they all agree
        SourceRow {
            visible: Sys.hasInputs
            name: "all"
            hosts: Sys.inputUnion
            current: Sys.inputAllNow
            onPicked: h => Sys.setInputAll(h)
        }

        Rectangle {
            visible: Sys.isDuo
            width: displayPopout.contentWidth; height: 1
            color: Theme.islandBorder
        }
        ToggleRow {
            visible: Sys.isDuo
            label: "sub screen"
            checked: Sys.subScreen
            onToggled: v => Sys.setSubScreen(v)
        }
        ToggleRow {
            visible: Sys.isDuo
            label: "touchpad"
            checked: Sys.touchpad
            onToggled: v => Sys.setTouchpad(v)
        }
        ToggleRow {
            visible: Sys.isDuo
            label: "auto-rotate"
            checked: Sys.autoRotate
            onToggled: v => Sys.setAutoRotate(v)
        }
    }
}
