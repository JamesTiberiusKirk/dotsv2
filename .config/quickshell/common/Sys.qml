pragma Singleton
import Quickshell
import Quickshell.Hyprland
import Quickshell.Io
import Quickshell.Services.UPower
import Quickshell.Networking
import QtQuick

// System stats not covered by a quickshell service.
Singleton {
    id: root

    property real cpu: 0            // 0..1
    property string memText: ""
    property real memUsed: 0        // 0..1, for the control center's meter
    property string swapText: ""
    property string diskFree: ""
    property real diskUsed: 0       // 0..1 of /, same

    property var cores: []          // per core load 0..1, same delta method as cpu
    property real memTotalKb: 0
    property real memUsedKb: 0      // MemTotal - MemAvailable, what memText shows
    property real memCacheKb: 0     // MemAvailable - MemFree
    property real memFreeKb: 0
    property real swapUsed: 0       // 0..1, 0 without swap

    // Demand counters: whoever shows the data adds 1 and takes it back on hide
    // and on destruction (see ControlCenter.wantsStats), so two screens cannot
    // undo each other and nothing polls for a closed page.
    property int cpuDetail: 0       // cpu/mem tick 1s instead of 3s; load and topCpu every 3s
    property int memDetail: 0       // topMem
    property int diskDetail: 0      // diskRead / diskWrite
    property int sensorsWanted: 0   // temps / fans
    property int storageWanted: 0   // filesystems / subvols / btrfs

    property string loadText: ""    // "7.7  6.1  4.9"
    property var topCpu: []         // [{ name, pct }], 100 = one core
    property var topMem: []         // [{ name, kb }]
    property var temps: []          // [{ kind: cpu|ssd|wifi|other, name, c, max }]
    property var fans: []           // [{ name, rpm }]
    property var filesystems: []    // [{ source, fs, size, used, avail, pct, mount, mounts }]
    property var subvols: []
    property var btrfsRows: []      // [{ name, size, used, pct }]
    property string btrfsFree: ""
    property real diskRead: 0       // bytes per second, all physical disks
    property real diskWrite: 0
    // written by the disk-usage cron job; see parseUsage
    property var diskUsage: []      // [{ name, kb, detail }], biggest first; detail is "" or one line of what is inside
    property real diskUsageAt: 0    // epoch seconds, 0 = never measured
    property real diskUsageUsed: 0  // kb used on /
    // what PowerPopout and the LCARS power page show
    readonly property var topProcs: topCpu.filter(p => p.pct > 0.5).slice(0, 2)

    // Pure text -> data parsers, no reference to root, so a node script can
    // run them against captured output (the markers are what it cuts on).
    // parse:begin
    function sizeText(kb) {
        const u = ["K", "M", "G", "T"];
        let v = Number(kb) || 0, i = 0;
        while (v >= 1024 && i < 3) { v /= 1024; i++; }
        const t = v.toFixed(1);
        return (v >= 10 || t === "10.0" ? String(Math.round(v)) : t) + u[i];
    }
    // prev: { idle, total, cores: [{ idle, total }] } from the last call, or null
    function parseStat(text, prev) {
        const all = [], cores = [];
        let cpu = -1;
        for (const l of text.split("\n")) {
            const m = l.match(/^cpu(\d*)\s+(.*)$/);
            if (!m) continue;
            const f = m[2].trim().split(/\s+/).map(Number);
            const s = { idle: f[3] + f[4], total: f.reduce((a, b) => a + b, 0) };
            if (m[1] === "") all.push(s); else cores.push(s);
        }
        const load = (c, p) => {
            const dt = c.total - p.total;
            return dt > 0 ? Math.max(0, Math.min(1, 1 - (c.idle - p.idle) / dt)) : 0;
        };
        if (prev && all.length) {
            const dt = all[0].total - prev.total;
            if (dt > 0) cpu = 1 - (all[0].idle - prev.idle) / dt;
        }
        return {
            cpu: cpu,
            cores: prev && prev.cores && prev.cores.length === cores.length ? cores.map((c, i) => load(c, prev.cores[i])) : null,
            prev: { idle: all.length ? all[0].idle : 0, total: all.length ? all[0].total : 0, cores: cores }
        };
    }
    function parseMeminfo(text) {
        const m = {};
        for (const line of text.split("\n")) {
            const p = line.split(/[:\s]+/);
            m[p[0]] = Number(p[1]);
        }
        return {
            total: m.MemTotal || 0, used: (m.MemTotal - m.MemAvailable) || 0,
            cache: Math.max(0, (m.MemAvailable - m.MemFree) || 0), free: m.MemFree || 0,
            swapTotal: m.SwapTotal || 0, swapFree: m.SwapFree || 0
        };
    }
    function parseLoad(text) {
        const f = text.trim().split(/\s+/).slice(0, 3);
        return f.length === 3 && f.every(x => x !== "" && isFinite(x)) ? f.map(x => Number(x).toFixed(1)).join("  ") : "";
    }
    // "<number> <name>" lines from the awk pipelines, heaviest first
    function parseRanked(text, key) {
        const out = [];
        for (const l of text.split("\n")) {
            const f = l.trim().split(/\s+/);
            if (f.length < 2 || !isFinite(f[0])) continue;
            const o = { name: f[1] };
            o[key] = Number(f[0]);
            out.push(o);
        }
        return out.sort((a, b) => b[key] - a[key]).slice(0, 5);
    }
    function parseSensors(text) {
        let j;
        try { j = JSON.parse(text); } catch (e) { return { temps: [], fans: [] }; }
        const t = [], f = [];
        for (const chip in j) {
            const base = chip.split("-")[0];
            if (/^(ucsi|BAT)/.test(base)) continue;
            for (const lab in j[chip]) {
                const o = j[chip][lab];
                if (typeof o !== "object") continue;
                let temp = null, max = 100, rpm = null;
                for (const k in o) {
                    if (/^temp\d+_input$/.test(k)) temp = o[k];
                    else if (/^temp\d+_max$/.test(k) && o[k] > 0 && o[k] < 200) max = o[k];
                    else if (/^fan\d+_input$/.test(k)) rpm = o[k];
                }
                if (rpm !== null) { f.push({ name: lab.replace(/_/g, " ").toLowerCase(), rpm: Math.round(rpm) }); continue; }
                if (temp === null) continue;
                if (base === "coretemp" && lab !== "Package id 0") continue;
                if (base === "nvme" && lab !== "Composite") continue;
                const wifi = base.indexOf("iwlwifi") === 0;
                const kind = base === "coretemp" || ((base === "k10temp" || base === "zenpower") && (lab === "Tctl" || lab === "Tdie")) ? "cpu"
                    : base === "nvme" ? "ssd" : wifi ? "wifi" : "other";
                const name = base === "coretemp" ? "cpu package" : base === "nvme" ? "ssd" : wifi ? "wifi"
                    : (base + " " + lab).toLowerCase().replace(/_/g, " ");
                t.push({ kind: kind, name: name, c: temp, max: max });
            }
        }
        return { temps: t, fans: f };
    }
    // text of the df / findmnt / btrfs command, three parts split by "---" lines
    function parseStore(text) {
        const [a, b, c] = text.split(/^---$/m);
        const fs = {}, order = [];
        for (const l of (a || "").split("\n")) {
            const f = l.trim().split(/\s+/);
            if (f.length < 7) continue;
            if (!fs[f[0]]) { fs[f[0]] = { source: f[0], fs: f[1], size: f[2], used: f[3], avail: f[4], pct: parseInt(f[5]) || 0, mount: f[6], mounts: [] }; order.push(f[0]); }
            fs[f[0]].mounts.push(f[6]);
        }
        const sv = [], rows = [];
        let free = "";
        for (const l of (b || "").split("\n")) {
            const m = l.trim().match(/^(\S+)\s+\S*\[\/?(.*)\]$/);
            if (m) sv.push({ mount: m[1], sub: m[2] });
        }
        for (const l of (c || "").split("\n")) {
            const m = l.match(/^(Data|Metadata|System),\w+: Size:(\S+), Used:(\S+) \(([\d.]+)%\)/);
            if (m) rows.push({ name: m[1].toLowerCase(), size: m[2].replace(/i?B$/, ""), used: m[3].replace(/i?B$/, ""), pct: Math.round(Number(m[4])) });
            const fr = l.match(/^\s*Free \(estimated\):\s+(\S+)/);
            if (fr) free = fr[1].replace(/i?B$/, "");
        }
        return {
            filesystems: order.map(k => Object.assign({}, fs[k], { mounts: fs[k].mounts.join("  ") })),
            subvols: sv, btrfsRows: rows, btrfsFree: free
        };
    }
    // prev: { r, w, t } sectors and time of the last call, or null. 512 byte sectors.
    function parseDiskstats(text, prev, nowMs) {
        let r = 0, w = 0;
        for (const l of text.split("\n")) {
            const f = l.trim().split(/\s+/);
            if (f.length < 10 || !/^(nvme\d+n\d+|sd[a-z]+|vd[a-z]+|mmcblk\d+)$/.test(f[2])) continue;
            r += Number(f[5]); w += Number(f[9]);
        }
        const dt = prev ? (nowMs - prev.t) / 1000 : 0;
        return {
            read: dt > 0 ? Math.max(0, (r - prev.r) * 512 / dt) : 0,
            write: dt > 0 ? Math.max(0, (w - prev.w) * 512 / dt) : 0,
            prev: { r: r, w: w, t: nowMs }
        };
    }
    // text of the disk-usage job's result: measured, used, row and detail lines, tab separated
    function parseUsage(text) {
        const r = { at: 0, used: 0, rows: [] };
        const detail = {};
        for (const l of String(text || "").split("\n")) {
            const f = l.split("\t");
            if (f[0] === "measured") r.at = Number(f[1]) || 0;
            else if (f[0] === "used") r.used = Number(f[1]) || 0;
            else if (f[0] === "row" && f.length >= 3 && Number(f[1]) > 0)
                r.rows.push({ name: f.slice(2).join("\t"), kb: Number(f[1]), detail: "" });
            else if (f[0] === "detail" && f.length >= 3) detail[f[1]] = f.slice(2).join("\t");
        }
        for (const x of r.rows) x.detail = detail[x.name] ?? "";
        r.rows.sort((a, b) => b.kb - a.kb);
        return r;
    }
    // parse:end

    // cpu: /proc/stat delta over the poll interval
    property var prevStat: null
    FileView {
        id: statFile
        path: "/proc/stat"
        onLoaded: {
            const r = root.parseStat(text(), root.prevStat);
            if (r.cpu >= 0) root.cpu = r.cpu;
            if (r.cores) root.cores = r.cores;
            root.prevStat = r.prev;
        }
    }
    FileView {
        id: memFile
        path: "/proc/meminfo"
        onLoaded: {
            const m = root.parseMeminfo(text());
            const gb = kb => (kb / 1048576).toFixed(kb / 1048576 >= 10 ? 0 : 1) + "G";
            root.memText = gb(m.used) + "/" + gb(m.total);
            root.memUsed = m.total > 0 ? m.used / m.total : 0;
            root.swapText = m.swapTotal > 0
                ? gb(m.swapTotal - m.swapFree) + "/" + gb(m.swapTotal) : "";
            root.memTotalKb = m.total;
            root.memUsedKb = m.used;
            root.memCacheKb = m.cache;
            root.memFreeKb = m.free;
            root.swapUsed = m.swapTotal > 0 ? (m.swapTotal - m.swapFree) / m.swapTotal : 0;
        }
    }
    Timer {
        interval: root.cpuDetail > 0 ? 1000 : 3000; running: true; repeat: true; triggeredOnStart: true
        onTriggered: { statFile.reload(); memFile.reload(); }
    }
    FileView {
        id: loadFile
        path: "/proc/loadavg"
        onLoaded: root.loadText = root.parseLoad(text())
    }

    // ---- sensors, storage and disk activity: only while a page asks ----
    Process {
        id: sensProc
        command: ["sh", "-c", "sensors -j 2>/dev/null"]
        stdout: StdioCollector {
            onStreamFinished: {
                const r = root.parseSensors(text);
                root.temps = r.temps;
                root.fans = r.fans;
            }
        }
    }
    Timer {
        interval: 4000; repeat: true; triggeredOnStart: true; running: root.sensorsWanted > 0
        onTriggered: sensProc.running = true
    }
    Process {
        id: storeProc
        // btrfs usage runs rootless with a warning (chunk detail needs root, Overall + profile lines do not)
        command: ["sh", "-c",
            "df -h --output=source,fstype,size,used,avail,pcent,target -x tmpfs -x devtmpfs -x efivarfs -x squashfs 2>/dev/null | tail -n +2;" +
            "echo ---; findmnt -rno TARGET,SOURCE -t btrfs 2>/dev/null; echo ---; btrfs filesystem usage / 2>/dev/null"]
        stdout: StdioCollector {
            onStreamFinished: {
                const r = root.parseStore(text);
                root.filesystems = r.filesystems;
                root.subvols = r.subvols;
                root.btrfsRows = r.btrfsRows;
                root.btrfsFree = r.btrfsFree;
            }
        }
    }
    // the file does not exist until the job has run once: stay empty then
    FileView {
        id: usageFile
        path: "/var/lib/jobs/disk-usage.tsv"
        printErrors: false
        onLoaded: {
            const r = root.parseUsage(text());
            root.diskUsage = r.rows;
            root.diskUsageAt = r.at;
            root.diskUsageUsed = r.used;
        }
    }
    Timer {
        interval: 30000; repeat: true; triggeredOnStart: true; running: root.storageWanted > 0
        onTriggered: { storeProc.running = true; usageFile.reload(); }
    }
    property var prevDisk: null
    FileView {
        id: diskstatsFile
        path: "/proc/diskstats"
        onLoaded: {
            const r = root.parseDiskstats(text(), root.prevDisk, Date.now());
            root.diskRead = r.read;
            root.diskWrite = r.write;
            root.prevDisk = r.prev;
        }
    }
    // a stale sample would average the gap, and the first sample after a
    // pause has to read 0 like the very first one
    onDiskDetailChanged: if (diskDetail <= 0) { prevDisk = null; diskRead = 0; diskWrite = 0; }
    Timer {
        interval: 2000; repeat: true; triggeredOnStart: true; running: root.diskDetail > 0
        onTriggered: diskstatsFile.reload()
    }

    // Primary-panel brightness as 0..1 (-1 = no backlight at all). Derived from
    // the enumeration below rather than polled separately — the bar Cell and the
    // OSD have always read this one number and still do.
    readonly property real backlight: backlights.length > 0 ? backlights[0].pct / 100 : -1
    function refreshBacklight() { refreshDisplays(); }

    // ---- displays ----
    // Host identity. /etc/hostname, not `hostnamectl` — that ships with
    // systemd and these are runit boxes. Read once: it cannot change.
    property string hostname: ""
    FileView {
        path: "/etc/hostname"
        onLoaded: root.hostname = text().trim()
    }
    // binstar is the Zenbook Duo: two panels, a sub-screen to toggle and an
    // accelerometer. Everywhere else those controls have nothing to drive.
    readonly property bool isDuo: hostname === "binstar"
    // archangel(1) is installed here: its daemon (`archangel watch`) publishes every
    // backlight and external monitor, so brightness comes from its state file
    // instead of the sysfs probe below. Not the same as isDuo: deathstar runs
    // the daemon for its DDC monitors and has none of the Duo hardware.
    property bool hostDaemon: false
    Process {
        running: true
        command: ["sh", "-c", "test -x ~/go/bin/archangel"]
        onExited: code => root.hostDaemon = code === 0
    }

    // Backlights, as [{ name, label, pct }]. Filtered to nodes backed by a DRM
    // connector: the bare glob also picks up asus_screenpad, which is stuck at
    // 0/255 forever and is not the Duo's second panel. Falls back to every
    // backlight if the filter finds none, so a host whose panel sits outside
    // /drm still gets a slider.
    property var backlights: []
    Process {
        id: blProbe
        command: ["sh", "-c",
            "list() { for d in /sys/class/backlight/*; do [ -r \"$d/brightness\" ] || continue;" +
            "[ -n \"$1\" ] && { readlink -f \"$d\" | grep -q '/drm/card' || continue; };" +
            "echo \"$(basename $d) $(cat $d/brightness) $(cat $d/max_brightness)\"; done; };" +
            "out=$(list drm); [ -n \"$out\" ] || out=$(list); echo \"$out\";" +
            "echo \"sync $(cat ${XDG_STATE_HOME:-$HOME/.local/state}/archangel/brightness-sync 2>/dev/null || echo on)\""]
        stdout: StdioCollector {
            onStreamFinished: {
                const devs = [];
                for (const line of text.split("\n")) {
                    const f = line.trim().split(/\s+/);
                    if (f.length < 2) continue;
                    if (f[0] === "sync") { root.brightnessSync = f[1] !== "off"; continue; }
                    if (f.length < 3) continue;
                    const maxB = Number(f[2]);
                    if (!(maxB > 0)) continue;
                    devs.push({ name: f[0], pct: Math.round(Number(f[1]) * 100 / maxB) });
                }
                // primary panel first: the glob is alphabetical, which on the
                // Duo puts card1-eDP-2 ahead of intel_backlight, and backlight
                // (above) reads element 0 as "the" screen brightness
                devs.sort((a, b) => root.blRank(a.name) - root.blRank(b.name));
                for (let i = 0; i < devs.length; i++)
                    devs[i].label = root.blLabel(devs[i].name, i);
                root.backlights = devs;
            }
        }
    }
    function blRank(name) {
        return name === "intel_backlight" || name === "amdgpu_bl0" || name === "acpi_video0" ? 0 : 1;
    }
    // The Duo's panels are physically stacked and archangel(1) already addresses them
    // as top/bottom, so the connector name would be a second vocabulary for the
    // same two things. Elsewhere: the connector name, or a positional fallback.
    function blLabel(name, i) {
        if (root.isDuo) return i === 0 ? "top" : "bottom";
        const m = name.match(/^card\d+-(.+)-backlight$/);
        if (m) return m[1];
        if (name === "intel_backlight" || name === "amdgpu_bl0") return "eDP-1";
        return i === 0 ? "screen" : "screen " + (i + 1);
    }
    // panels locked together (archangel owns the flag; the brightness keys honour it)
    property bool brightnessSync: true
    // What the panel renders. Locked, the panels hold one value between them, so
    // two sliders would be two views of the same number — drag either and the
    // other reads stale until the next poll. Show one.
    // off: the panel exists and its backlight is still writable, but the output
    // is disabled — turning it up would light nothing, so the row greys out.
    // External DDC monitors as [{ name: connector, pct }], kept OUT of
    // `backlights` on purpose: `backlight` (the bar % and OSD) reads
    // backlights[0], and the lock-collapse below counts internal panels — an
    // external in that array would hijack both. Enumerated by `archangel mon bright
    // ext`, which is a ddcutil detect (seconds), so only on panel open, never
    // on a heartbeat and never after a write (that would rebuild the slider
    // Repeater mid-drag — the trap monitors/backlights both warn about).
    // With the daemon running it reads them instead (duoState below); this
    // probe is the fallback for a host without `archangel watch`.
    property var externals: []
    property string extRaw: ""
    Process {
        id: extProbe
        running: false
        command: ["sh", "-c", "~/go/bin/archangel mon bright ext 2>/dev/null"]
        stdout: StdioCollector {
            onStreamFinished: {
                if (text === root.extRaw) return; // identical: don't rebuild
                root.extRaw = text;
                const ext = [];
                for (const line of text.split("\n")) {
                    const f = line.trim().split(/\s+/);
                    if (f.length < 2) continue;
                    const pct = Number(f[1]);
                    if (!(pct >= 0)) continue; // -1 = read failed, skip it
                    ext.push({ name: f[0], pct: Math.round(pct) });
                }
                root.externals = ext;
            }
        }
    }
    function isExternal(name) {
        for (let i = 0; i < externals.length; i++)
            if (externals[i].name === name) return true;
        return false;
    }

    // Locked, every monitor tracks one value, so one "brightness" row writes
    // them all (target "all" → archangel pushes both panels + every external).
    // Unlocked, one row per internal panel then one per external.
    readonly property var brightnessRows: (brightnessSync && (backlights.length + externals.length) > 1)
        // no internal panel (desktop): the row stands for the externals alone
        ? [{ name: root.hostDaemon ? "all" : backlights[0].name, label: "brightness",
             pct: (backlights[0] ?? externals[0]).pct, off: false }]
        : backlights.map(d => ({
            name: d.name, label: d.label, pct: d.pct,
            off: root.isDuo && !root.subScreen && d.name === "card1-eDP-2-backlight"
        })).concat(externals.map(e => ({
            name: e.name, label: e.name, pct: e.pct, off: false
        })))
    // name -> live pct for every monitor, reassigned on EVERY state update
    // (the Repeater rows are not: sliders read this so values follow the
    // hardware without a rebuild). "all" is the locked row: the top panel.
    property var brightnessPct: ({})
    function refreshDisplays() { blProbe.running = true; }

    // Long-running apps start as Hyprland's children (~/.scripts/hl-run), not
    // ours: qs's rlimits are poisoned by PipeWire (RLIMIT_RTTIME=0 without
    // rtkit), which got Brave SIGKILLed, and children here die with the bar.
    function launch(argv) {
        Quickshell.execDetached([Quickshell.env("HOME") + "/.scripts/hl-run"].concat(argv));
    }

    // Writes go through archangel on the Duo so the sync flag and the OSD stay
    // coherent with the hardware keys; elsewhere brightnessctl (common.txt)
    // is already installed and does the one thing needed.
    function setBrightness(dev, pct) {
        // "all" (locked) and a connector name (an external) both go straight to
        // archangel, which owns the panels' sysfs and the externals' coalescing.
        if (dev === "all" || isExternal(dev)) {
            Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon bright set " + pct + " " + dev]);
            return;
        }
        if (isDuo)
            Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon bright set " + pct
                + " " + (dev === "card1-eDP-2-backlight" ? "bottom" : "top")]);
        else
            Quickshell.execDetached(["brightnessctl", "-d", dev, "set", pct + "%"]);
    }
    function setBrightnessSync(on) {
        brightnessSync = on;
        Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon bright sync " + (on ? "on" : "off")]);
    }

    // sub-screen (eDP-2) and accelerometer follow — Duo only, archangel(1) owns both.
    // "monitors all": a mirrored output is absent from the plain monitors list
    // even though it is enabled, which reported the sub screen as off.
    property bool subScreen: true
    property bool autoRotate: false
    property bool touchpad: false   // bottom screen as a touchpad, set only from the daemon state
    // ax ay aw ah (touch area) then cx cy cw ch (exit corner), fractions of eDP-2; daemon overrides
    property var touchZones: [0.25, 0.4956, 0.5, 0.5, 0.76, 0.8956, 0.06, 0.1]
    function setSubScreen(on) {
        subScreen = on;
        Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon screen " + (on ? "on" : "off")]);
    }
    function setAutoRotate(on) {
        autoRotate = on;
        Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon autorotate " + (on ? "on" : "off")]);
    }
    // no optimistic set: the daemon can refuse (keyboard docked), its state file is the truth
    function setTouchpad(on) {
        Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon touchpad " + (on ? "on" : "off")]);
    }

    // ---- monitor scale ----
    // Output names for the display panel's scale rows, plus { name: scale }
    // beside it. Split like brightnessRows/brightnessPct: reassigning
    // `monitors` resets the Repeater and destroys every delegate, which
    // mid-click deletes the pill's own hit area and drops the keyboard
    // focus off the row. So it changes only on hotplug; a new scale lands in
    // `monScales` alone. Read on panel open and after a write, never on a
    // heartbeat.
    property var monitors: []
    property var monScales: ({})
    property var monInfo: ({})       // { name: "3840x2160 · 120 Hz" }, the mode in use
    Process {
        id: monProbe
        running: false
        command: ["sh", "-c", "hyprctl -j monitors 2>/dev/null | jq -c '[.[]|{name, scale, width, height, refreshRate}]'"]
        stdout: StdioCollector {
            onStreamFinished: {
                let list;
                try { list = JSON.parse(text.trim()); } catch (e) { return; }
                const s = {}, info = {};
                for (const m of list) {
                    s[m.name] = m.scale;
                    info[m.name] = m.width + "x" + m.height + " · " + Math.round(m.refreshRate) + " Hz";
                }
                root.monScales = s;
                root.monInfo = info;
                const names = list.map(m => m.name);
                if (names.join() !== root.monitors.join()) root.monitors = names;
            }
        }
    }
    // Hyprland refuses a scale that gives a non-integer logical size and picks
    // the nearest one that does — 1.5 on a 2560-wide panel comes back as 1.6 —
    // so the displayed value has to come from the compositor, not from us.
    // Deliberately does NOT touch `monitors`: the row echoes the click
    // locally (ScaleRow.shown) so this array changes only when the probe
    // brings back something genuinely new. Rewriting it here would rebuild
    // the Repeater on every click and delete the pill's own MouseArea, or
    // the row holding keyboard focus, mid-gesture.
    function setScale(name, s) {
        Quickshell.execDetached(["sh", "-c",
            "~/go/bin/archangel mon scale " + name + " " + s]);
        monReadback.restart();
    }
    // Give the modeset time to land before reading the scale back.
    Timer { id: monReadback; interval: 1200; onTriggered: monProbe.running = true }

    // Polling stops while the panel is open. backlights is a plain array
    // reassigned wholesale, which resets the Repeater and destroys every slider
    // delegate — mid-drag that deletes the MouseArea out from under the gesture.
    // Nothing is lost by holding still: while the panel is open the user is the
    // one writing brightness, and the archangel state probe forks hyprctl+jq that
    // nothing reads when it is closed.
    property bool panelPopout: false     // written by the normal popouts
    property bool lcarsPanel: false      // written by LCARS (quickshell-lcars/LiveData.qml)
    readonly property bool panelOpen: panelPopout || lcarsPanel
    onPanelOpenChanged: if (panelOpen) poll();

    // Asks the bar to toggle a popout by name (calendar, system, display,
    // power, network, audio, bluetooth, tailscale). The bar is one panel per
    // screen, so this cannot reach a popout directly — every panel hears it
    // and only the one on the focused monitor answers. The menu uses it.
    signal togglePanel(string name)

    // Fired when the machine comes back from suspend. Qt timers run on the
    // monotonic clock, which stops during sleep, so anything scheduled "in
    // 40 seconds" before the lid closed still has 40 seconds to wait after
    // it opens — the bar clock showed the pre-sleep minute until then.
    // elogind announces resume on the system bus (PrepareForSleep false);
    // there is no D-Bus API in QML, so a filtered dbus-monitor sits on that
    // one signal. Idle on a socket read between events.
    // Waking up, for the bar clock (SystemClock does not resync across sleep).
    // Only listens: screens around sleep are hypridle's (scripts/idle: off
    // before, on + layout after) — this used to blank them as well, a second
    // owner of the same job. No D-Bus API in QML, so a filtered dbus-monitor
    // sits on the one signal.
    signal resumed()
    Process {
        id: sleepWatch
        running: true
        command: ["dbus-monitor", "--system",
                  "type='signal',interface='org.freedesktop.login1.Manager',member='PrepareForSleep'"]
        stdout: SplitParser {
            onRead: line => { if (line.indexOf("boolean false") !== -1) root.resumed(); }
        }
        // the bus daemon restarting would take the monitor with it
        onExited: restartWatch.restart()
    }
    Timer { id: restartWatch; interval: 5000; onTriggered: sleepWatch.running = true }
    // Close every popout and the drawer, on every screen. Bound to Esc via the
    // `popout` submap below; the bar panels listen.
    signal closeAll()

    // How many bar panels currently have a popout up (one per screen), plus
    // the drawer. While anything is open Hyprland sits in the `popout` submap,
    // whose only binding is Esc → closeAll — a mouse-opened popout takes no
    // keyboard focus (that broke pointer focus on the bell), so Esc has to be
    // caught at the compositor. Everything else passes through a submap.
    property int barPopoutsOpen: 0
    readonly property bool anythingOpen: barPopoutsOpen > 0 || Notifs.centerOpen
    onAnythingOpenChanged: if (!anythingOpen) kbdNav = false
    // How many bar panels have a popout holding the keyboard — opened from
    // the menu, or showing an InputField. While one of these is up the
    // `popout` submap is off and the popout handles Esc itself
    // (AttachedPanel, InputField), so the submap's Esc cannot fire twice.
    property int barPopoutsGrabbing: 0
    // Set by the launcher while it is open (its own submap, see binds.lua).
    property bool launcherOpen: false

    // The one place Hyprland's submap is decided. Two writers used to each
    // dispatch on their own events, and whichever ran last won.
    readonly property string submap: launcherOpen ? "launcher"
        : anythingOpen && barPopoutsGrabbing === 0 ? "popout" : "reset"
    // Deferred: one popout closing moves both counters, one after the other,
    // and dispatching each step would send a "popout" between two "reset"s —
    // dispatches are not guaranteed to land in order. callLater coalesces
    // them into one dispatch of the settled value.
    onSubmapChanged: Qt.callLater(root.applySubmap)
    function applySubmap() { Hyprland.dispatch('hl.dsp.submap("' + submap + '")'); }
    // Set by openPanel before the popout maps: Hyprland only hands an OnDemand
    // layer focus on map, so this has to be true by the time it appears.
    property bool kbdNav: false
    function openPanel(name) {
        kbdNav = true;
        togglePanel(name);
        // togglePanel runs its handlers inline, so this sees the result: no
        // panel answered (no focused monitor matched), or the row toggled an
        // open popout shut. Either way nothing must stay flagged.
        if (!anythingOpen) kbdNav = false;
    }
    function poll() {
        monProbe.running = true;
        if (root.hostDaemon) {
            // the daemon owns the i2c bus: it re-detects and re-reads the
            // externals (seconds), then rewrites the state file once more
            Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon bright refresh"]);
            root.applyDuoState(true);
        } else {
            blProbe.running = true;
        }
    }
    Timer {
        interval: 2000; running: !root.panelOpen && !root.hostDaemon; repeat: true; triggeredOnStart: true
        onTriggered: blProbe.running = true
    }

    // ---- Duo: the daemon's state file ----
    // `archangel watch` looks at the hardware (dock, keyboard level, bottom panel,
    // autorotate, every backlight and external) and rewrites
    // $XDG_RUNTIME_DIR/archangel/state only when something differs; see archangel/publish.go.
    // This replaces four timers that each forked a shell every 2-5s.
    //
    // Slider rows are only rebuilt while the panel is closed (or when the set
    // of monitors changes): reassigning backlights/externals destroys the
    // Repeater's delegates, so doing it on every write would delete the slider
    // out from under a drag. The one exception is the re-read poll() asks for
    // on open: archangel bumps "refreshed N" when it lands (seconds later), and only
    // that number moving — never our own slider writes — rebuilds open rows.
    property int duoRefreshed: -1
    FileView {
        id: duoState
        path: root.hostDaemon ? Quickshell.env("XDG_RUNTIME_DIR") + "/archangel/state" : ""
        watchChanges: true
        onFileChanged: reload()
        onLoaded: root.applyDuoState(false)
        // qs and archangel both start at login; until archangel's first write there is no
        // file to watch, so keep knocking
        onLoadFailed: duoStateRetry.restart()
    }
    Timer { id: duoStateRetry; interval: 2000; onTriggered: duoState.reload() }
    function applyDuoState(force) {
        const text = duoState.text();
        if (!text) return; // mid-write: the next change event brings the rest
        const devs = [], ext = [];
        let refreshed = root.duoRefreshed;
        // monitor inputs (KVM): all stay empty when the daemon writes none
        let dHost = "";
        const dLabels = {}, dHosts = {}, dNow = {};
        for (const line of text.split("\n")) {
            const f = line.trim().split(/\s+/);
            switch (f[0]) {
            case "docked": root.duoKbd = f[1] === "on"; break;
            case "kbdlevel": root.kbdBacklight = Number(f[1]) || 0; break;
            case "bottom": root.subScreen = f[1] === "on"; break;
            case "autorotate": root.autoRotate = f[1] === "on"; break;
            case "touchpad": root.touchpad = f[1] === "on"; break;
            case "touchzones": {
                const z = f.slice(1).map(Number);
                // only reassign on change, so bindings on touchZones do not re-run per state write
                if (z.length === 8 && z.every(Number.isFinite) && z.join() !== root.touchZones.join())
                    root.touchZones = z;
                break;
            }
            case "sync": root.brightnessSync = f[1] !== "off"; break;
            case "bl": devs.push({ name: f[1], pct: Number(f[2]) }); break;
            case "ext": ext.push({ name: f[1], pct: Number(f[2]) }); break;
            case "refreshed": refreshed = Number(f[1]); break;
            case "host": dHost = f[1] ?? ""; break;
            case "inputlabel": if (f.length > 2) dLabels[f[1]] = f.slice(2).join(" "); break;
            case "inputs": if (f.length > 2) dHosts[f[1]] = f[2].split(",").filter(h => h !== ""); break;
            case "input": if (f.length > 2) dNow[f[1]] = f[2]; break;
            }
        }
        // who and what now: reassigned on every update, nothing is built from them
        root.daemonHost = dHost;
        root.inputLabels = dLabels;
        root.inputNow = dNow;
        // which hosts a monitor can show: the selector rows are built from
        // this, so it is only reassigned when its content changed
        const hKey = Object.keys(dHosts).map(k => k + ":" + dHosts[k].join(",")).join(";");
        if (hKey !== root.inputKey) {
            const union = [];
            for (const k of Object.keys(dHosts))
                for (const h of dHosts[k])
                    if (!union.includes(h)) union.push(h);
            root.inputKey = hKey;
            root.inputHosts = dHosts;
            root.inputUnion = union;
        }
        devs.sort((a, b) => root.blRank(a.name) - root.blRank(b.name));
        for (let i = 0; i < devs.length; i++)
            devs[i].label = root.blLabel(devs[i].name, i);
        const live = {};
        for (const d of devs.concat(ext)) live[d.name] = d.pct;
        if (devs.length) live.all = devs[0].pct;
        else if (ext.length) live.all = ext[0].pct; // no internal panel
        root.brightnessPct = live;
        const names = a => a.map(d => d.name).join(",");
        if (force || !root.panelOpen || names(devs) !== names(root.backlights))
            root.backlights = devs;
        const fresh = refreshed !== root.duoRefreshed;
        root.duoRefreshed = refreshed;
        if (force || !root.panelOpen || fresh || names(ext) !== names(root.externals))
            root.externals = ext;
    }

    // ---- monitor inputs (KVM) ----
    // From the daemon's state file only; every one of these stays empty on a
    // host without `archangel watch` or without mon.inputs configured, and the
    // display panel then shows nothing extra. Same split as monitors/monScales:
    // inputHosts (connector -> [host], config order) and inputUnion drive the
    // selector rows and change only when their content does (inputKey is the
    // joined string compared first); inputNow (connector -> host now, "?" =
    // unknown) is rewritten on every update and on every click.
    property string daemonHost: ""          // this machine, as the daemon names it
    property var inputLabels: ({})          // host -> label
    property var inputHosts: ({})
    property var inputUnion: []             // every host any monitor can show, first seen first
    property string inputKey: ""
    property var inputNow: ({})
    readonly property bool hasInputs: Object.keys(inputHosts).length > 0
    // The host every monitor with inputs shows right now, "" when they differ
    // (or any is unknown): the `all` row lights from this.
    readonly property string inputAllNow: {
        const ks = Object.keys(inputHosts);
        if (ks.length === 0) return "";
        const h = inputNow[ks[0]] ?? "";
        for (const k of ks)
            if ((inputNow[k] ?? "") !== h) return "";
        return h === "?" ? "" : h;
    }
    function inputLabel(host) { return inputLabels[host] || host; }
    // Local echo first (like setBrightnessSync), then the CLI. A switch that
    // did not land changes nothing in the state file, so no update would ever
    // correct the echo: inputEcho re-reads the file a moment later.
    Timer { id: inputEcho; interval: 3000; onTriggered: duoState.reload() }
    function setInput(conn, host) {
        const m = Object.assign({}, inputNow);
        m[conn] = host;
        inputNow = m;
        Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon input " + conn + " " + host]);
        inputEcho.restart();
    }
    function setInputAll(host) {
        const m = Object.assign({}, inputNow);
        for (const k of Object.keys(inputHosts))
            if (inputHosts[k].includes(host)) m[k] = host;
        inputNow = m;
        Quickshell.execDetached(["sh", "-c", "~/go/bin/archangel mon input all " + host]);
        inputEcho.restart();
    }

    // Zenbook Duo keyboard backlight. The firmware exposes no readable node, so
    // the level is whatever archangel(1) last set (it pushes via the osd ipc handler);
    // duoKbd just tracks whether the keyboard is docked at all.
    property int kbdBacklight: 0
    property bool duoKbd: false
    // "<docked> <level> <bottom-screen>" — level comes from archangel's runtime file so
    // a quickshell restart picks the real value back up instead of guessing 0.
    // Only on a host without `archangel watch`; with the daemon the state file
    // (applyDuoState) carries all three.
    Process {
        id: duoKbdProbe
        command: ["sh", "-c",
            "grep -lx 1bf2 /sys/bus/usb/devices/*/idProduct >/dev/null 2>&1 && p=1 || p=0;" +
            "echo \"$p $(cat ${XDG_RUNTIME_DIR:-/tmp}/archangel-kbd-backlight 2>/dev/null || echo 0)" +
            " $(~/go/bin/archangel mon screen status 2>/dev/null || echo -)\""]
        stdout: SplitParser {
            onRead: data => {
                const f = data.trim().split(/\s+/);
                root.duoKbd = f[0] === "1";
                root.kbdBacklight = Number(f[1]) || 0;
                // "-" on a host with no archangel binary: leave subScreen alone rather
                // than reporting a panel that does not exist as switched off
                if (f[2] === "on" || f[2] === "off") root.subScreen = f[2] === "on";
            }
        }
    }
    Timer {
        interval: 5000; running: !root.hostDaemon; repeat: true; triggeredOnStart: true
        onTriggered: duoKbdProbe.running = true
    }

    // ---- power panel ----
    // Profiles themselves need nothing here: Quickshell.Services.UPower exposes
    // PowerProfiles.profile as a writable property, so the panel binds straight
    // to the daemon. The rest of the panel is what has no binding.
    //
    // Its own flag, not panelOpen: that one also gates the Duo state probe, so
    // sharing it would fork hyprctl+jq every 2s for a panel that shows neither.
    property bool powerPanelPopout: false
    property bool lcarsPowerPanel: false
    readonly property bool powerPanelOpen: powerPanelPopout || lcarsPowerPanel

    // Ultra power-save (~/.scripts/powersave): the state file holds 1 or 0 and
    // always exists, so watchChanges tracks it — a toggle from the shell
    // repaints straight away, not on the next panel open. Theme reads this to
    // drop every translucent surface to opaque.
    property bool ultraSave: false
    FileView {
        path: Quickshell.env("XDG_RUNTIME_DIR") + "/ultrasave"
        watchChanges: true
        onFileChanged: reload()
        onLoaded: root.ultraSave = text().trim() === "1"
        onLoadFailed: root.ultraSave = false
    }
    // Look flags (~/.scripts/glass): persisted 1/0 files, missing = on. The
    // script writes both files on every toggle so the watches have a file.
    readonly property string lookDir: (Quickshell.env("XDG_STATE_HOME") || Quickshell.env("HOME") + "/.local/state") + "/glass"
    property bool glassOn: true
    property bool transparencyOn: true
    // bar + screen frame glass/blur; off = solid bar regardless of the others
    property bool barOn: true
    // Theme reads this to drop every translucent surface to opaque.
    readonly property bool opaque: ultraSave || !transparencyOn
    FileView {
        path: root.lookDir + "/glass"
        watchChanges: true
        onFileChanged: reload()
        onLoaded: root.glassOn = text().trim() !== "0"
        onLoadFailed: root.glassOn = true
    }
    FileView {
        path: root.lookDir + "/transparency"
        watchChanges: true
        onFileChanged: reload()
        onLoaded: root.transparencyOn = text().trim() !== "0"
        onLoadFailed: root.transparencyOn = true
    }
    FileView {
        path: root.lookDir + "/bar"
        watchChanges: true
        onFileChanged: reload()
        onLoaded: root.barOn = text().trim() !== "0"
        onLoadFailed: root.barOn = true
    }
    function setLook(flag, on) {
        root[flag + "On"] = on;
        Quickshell.execDetached([Quickshell.env("HOME") + "/.scripts/glass", flag, on ? "on" : "off"]);
    }

    // off takes the daemon profile to land on, so the script's own
    // `powerprofilesctl set` cannot race a segment click that follows it.
    function setUltraSave(on, profile) {
        ultraSave = on;
        Quickshell.execDetached([Quickshell.env("HOME") + "/.scripts/powersave"]
            .concat(on ? ["on"] : ["off", profile ?? "balanced"]));
    }

    // Charging ceiling, as a percentage. -1 when the machine has no such node
    // (desktops, and laptops whose firmware does not expose one), 100 when
    // nothing is capping. This is the applied value, not the configured one:
    // UPower holds 80 ready whether or not the limit is switched on, and only
    // sysfs says which is true right now.
    property int chargeLimit: -1
    readonly property bool chargeLimitOn: chargeLimit > 0 && chargeLimit < 100
    // The internal battery's kernel name ("BAT0", "BAT1", "CMB0"...). Not
    // displayDevice.nativePath — that is UPower's synthetic aggregate and
    // reports "". isLaptopBattery drops the mouse and keyboard cells, which
    // are also batteries as far as UPower is concerned.
    // The real battery object, not UPower.displayDevice. displayDevice is a
    // synthetic aggregate: it carries percentage and time-to-empty fine, but
    // reports Capacity 0 and NativePath "" — so battery health and the kernel
    // name both have to come from the device itself.
    readonly property var batteryDevice: {
        const devs = UPower.devices?.values ?? [];
        for (const d of devs)
            if (d.isLaptopBattery && d.nativePath) return d;
        return null;
    }
    readonly property string batteryName: batteryDevice?.nativePath ?? ""
    FileView {
        id: chargeLimitFile
        path: root.batteryName
            ? "/sys/class/power_supply/" + root.batteryName + "/charge_control_end_threshold"
            : ""
        onLoaded: root.chargeLimit = Number(text().trim())
        onLoadFailed: root.chargeLimit = -1
    }
    // UPower 1.91 owns the write (it runs as root, and re-applies across
    // reboots and resume), so this needs no udev rule and no sudo — the
    // enable-charging-limit polkit action is allow_active. The 80% ceiling is
    // compiled into upowerd: ChargeEndThreshold is not a writable property, so
    // this is on/off and not a slider.
    function setChargeLimit(on) {
        if (!batteryName) return;
        Quickshell.execDetached(["busctl", "call", "org.freedesktop.UPower",
            "/org/freedesktop/UPower/devices/battery_" + batteryName,
            "org.freedesktop.UPower.Device", "EnableChargeThreshold",
            "b", on ? "true" : "false"]);
        chargeLimitSettle.restart();
    }
    // sysfs lands a beat after the call returns, and it is a kernel attribute
    // that never fires an inotify event — so re-read on a delay rather than
    // watching the file.
    Timer { id: chargeLimitSettle; interval: 400; onTriggered: chargeLimitFile.reload() }

    // Top CPU consumers, topCpu above. CPU time, not watts: nothing on Linux
    // attributes power per process without a powertop calibration run, and even
    // that is an estimate. Useful as "what is keeping the CPU awake".
    // Grouped by program (first word of the command line, path and login dash
    // and trailing colon stripped), so a browser is one row, not forty.
    Process {
        id: procProbe
        // Two samples, not one: %CPU in a single top pass (and ps pcpu) is an
        // average over the process lifetime, which reports a long-idle process
        // as busy forever. Only the second block measures the 0.5s interval, so
        // awk keeps resetting and prints whatever the last header left behind.
        // -w512 stops top truncating COMMAND to the terminal width. top itself is
        // skipped: its own sampling would otherwise sit in its own list.
        command: ["sh", "-c",
            "top -bn2 -d 0.5 -w512 -c -o %CPU 2>/dev/null | " +
            "awk '/^ *PID/{delete s;next} $1~/^[0-9]+$/&&$9+0>0{c=$12; " +
            "if(c~/^\\[/){sub(/^\\[/,\"\",c);sub(/[\\/:\\]].*/,\"\",c)}else{sub(/^-/,\"\",c);sub(/:$/,\"\",c);sub(/.*\\//,\"\",c)} " +
            "if(c==\"\"||c==\"top\")next; s[c]+=$9} END{for(k in s)print s[k], k}' | sort -rn | head -5"]
        stdout: StdioCollector {
            onStreamFinished: root.topCpu = root.parseRanked(text, "pct")
        }
    }
    Process {
        id: memProbe
        command: ["sh", "-c",
            "ps -eo rss=,args= | awk '$1>0{c=$2; " +
            "if(c~/^\\[/){sub(/^\\[/,\"\",c);sub(/[\\/:\\]].*/,\"\",c)}else{sub(/^-/,\"\",c);sub(/:$/,\"\",c);sub(/.*\\//,\"\",c)} " +
            "if(c==\"\")next; s[c]+=$1} END{for(k in s)print s[k], k}' | sort -rn | head -5"]
        stdout: StdioCollector {
            onStreamFinished: root.topMem = root.parseRanked(text, "kb")
        }
    }
    Timer {
        interval: 3000; running: root.powerPanelOpen || root.cpuDetail > 0; repeat: true; triggeredOnStart: true
        onTriggered: {
            procProbe.running = true;
            if (root.powerPanelOpen) chargeLimitFile.reload();
            if (root.cpuDetail > 0) loadFile.reload();
        }
    }
    Timer {
        interval: 3000; running: root.memDetail > 0; repeat: true; triggeredOnStart: true
        onTriggered: memProbe.running = true
    }

    // ---- night light (hyprsunset) ----
    // "on|off <kelvin>". The script is the single source of truth for both the
    // stored temperature and what counts as "on" — see its header for why that
    // is process lifetime rather than hyprsunset's identity mode.
    property bool nightLight: false
    property int nightTemp: 3500
    Process {
        id: nightProbe
        command: ["sh", "-c", "~/.config/hypr/scripts/nightlight status 2>/dev/null"]
        stdout: SplitParser {
            onRead: data => {
                const f = data.trim().split(/\s+/);
                if (f[0] !== "on" && f[0] !== "off") return;
                root.nightLight = f[0] === "on";
                const t = Number(f[1]);
                if (t > 0) root.nightTemp = t;
            }
        }
    }
    function setNightLight(on) {
        nightLight = on;
        Quickshell.execDetached(["sh", "-c",
            "~/.config/hypr/scripts/nightlight " + (on ? "on" : "off")]);
    }
    // Setting a temperature switches it on, matching the script: a value that
    // nothing is applying is not worth showing as a change.
    function setNightTemp(k) {
        nightTemp = k;
        nightLight = true;
        Quickshell.execDetached(["sh", "-c",
            "~/.config/hypr/scripts/nightlight set " + k]);
    }

    // ---- idle ladder (hypridle via scripts/idle) ----
    // key=value lines from `idle status`; the script owns the settings file
    // and the generated hypridle.conf. "keep awake" (idleAwake) drops the
    // timeout listeners but keeps hypridle alive so suspend still locks first.
    property bool idleRunning: true
    property bool idleAwake: false
    property int idleLock: 5
    property bool idleLockOn: true
    property int idleScreen: 10
    property bool idleScreenOn: true
    property int idleSuspend: 30
    property bool idleSuspendOn: false
    // one-shot sleep timer (`idle timer`): epoch deadline, 0 = none running.
    // Counts down locally (the bar shows it with the panel shut, when the
    // probe is idle); the probe re-syncs it, and one run at startup picks up
    // a timer that outlived a shell restart.
    // sleepTimerMin is just the stepper's pick while nothing runs.
    property real sleepTimerEnd: 0
    property real sleepNow: Date.now() / 1000
    readonly property int sleepTimerLeft: Math.max(0, sleepTimerEnd - sleepNow)
    Timer {
        interval: 30000; running: root.sleepTimerEnd > 0; repeat: true
        onTriggered: root.sleepNow = Date.now() / 1000
    }
    Component.onCompleted: idleProbe.running = true
    property string sleepTimerAction: "suspend"
    property int sleepTimerMin: 120
    Process {
        id: idleProbe
        command: ["sh", "-c", "~/.config/hypr/scripts/idle status 2>/dev/null"]
        stdout: SplitParser {
            onRead: data => {
                const [k, v] = data.trim().split("=");
                switch (k) {
                case "running": root.idleRunning = v === "1"; break;
                case "awake": root.idleAwake = v === "1"; break;
                case "lock": root.idleLock = Number(v); break;
                case "lock_on": root.idleLockOn = v === "1"; break;
                case "screen": root.idleScreen = Number(v); break;
                case "screen_on": root.idleScreenOn = v === "1"; break;
                case "suspend": root.idleSuspend = Number(v); break;
                case "suspend_on": root.idleSuspendOn = v === "1"; break;
                case "timer_end": root.sleepNow = Date.now() / 1000; root.sleepTimerEnd = Number(v); break;
                case "timer_action": root.sleepTimerAction = v; break;
                }
            }
        }
    }
    // Optimistic local set + fire the script, like the night light setters;
    // the panel-open probe below re-syncs from the file afterwards.
    function setIdleAwake(on) {
        idleAwake = on;
        Quickshell.execDetached(["sh", "-c",
            "~/.config/hypr/scripts/idle awake " + (on ? "on" : "off")]);
    }
    function setIdleStage(stage, on) {
        if (stage === "lock") idleLockOn = on;
        else if (stage === "screen") idleScreenOn = on;
        else idleSuspendOn = on;
        Quickshell.execDetached(["sh", "-c",
            "~/.config/hypr/scripts/idle " + (on ? "on " : "off ") + stage]);
    }
    // Dragging a stage's timeout also enables it, matching the script (and
    // the temperature slider): a minute count nothing applies means nothing.
    function setIdleMinutes(stage, min) {
        if (stage === "lock") { idleLock = min; idleLockOn = true; }
        else if (stage === "screen") { idleScreen = min; idleScreenOn = true; }
        else { idleSuspend = min; idleSuspendOn = true; }
        Quickshell.execDetached(["sh", "-c",
            "~/.config/hypr/scripts/idle set " + stage + " " + min]);
    }
    function setSleepTimer(min, action) {
        sleepTimerMin = min;
        sleepTimerAction = action;
        sleepNow = Date.now() / 1000;
        sleepTimerEnd = sleepNow + min * 60;
        Quickshell.execDetached(["sh", "-c",
            "~/.config/hypr/scripts/idle timer " + min + " " + action]);
    }
    function cancelSleepTimer() {
        sleepTimerEnd = 0;
        Quickshell.execDetached(["sh", "-c", "~/.config/hypr/scripts/idle timer off"]);
    }
    // Only polled while the display panel is open — nothing in the bar itself
    // shows idle state, so the always-on 5s tick stays out of it.
    Timer {
        interval: 3000; running: root.panelOpen; repeat: true; triggeredOnStart: true
        onTriggered: idleProbe.running = true
    }

    // Service statuses. These used to shell out to ~/.scripts/waybar/*.sh for a
    // JSON blob with a .text field; that whole directory is gone, so the three
    // probes had been forking every five seconds to produce empty strings. The
    // docker and vm summaries are now derived from the per-item lists below —
    // the same data, no extra process — and tailscale answers for itself.
    // Always rendered, count and all: hiding at zero made a dead daemon and an
    // idle one look identical, which is the one thing the cell exists to tell
    // apart. dockerUp is what separates them — the bar greys the cell when it
    // is false. The old waybar script had three states (OFF / 0 / N) and the
    // first port collapsed the first two into nothing.
    // Values only. The icon used to be prepended into these strings as a glyph;
    // it belongs to the cell that draws them, not to the data.
    readonly property bool dockerUp: dockerRunning
    readonly property string docker: "" + dockerList.length
    readonly property string vm: "" + vmList.length

    // tailscale: one `status --json` (18ms) feeds the bar cell and the panel,
    // so it is parsed once into fields rather than re-shelled per consumer.
    // Control needs no privilege since `tailscale set --operator=$USER`.
    property bool tsPresent: false
    property bool tsUp: false
    property string tsNode: ""
    property string tsIp: ""
    property string tsDns: ""           // full MagicDNS name, host.tailnet.ts.net
    property string tsExit: ""          // exit node in use, by tailnet IP
    property var tsHealth: []
    property var tsPeerList: []         // [{n, d, ip, on, ex}]
    property string tsRaw: ""

    readonly property int tsPeerCount: tsPeerList.length
    readonly property int tsPeersOnline: tsPeerList.filter(p => p.on).length
    readonly property var tsExitOptions: tsPeerList.filter(p => p.ex)
    readonly property string tsExitName: {
        const m = tsPeerList.find(p => p.ip === root.tsExit);
        return m ? m.n : "";
    }

    Process {
        id: tsProc
        command: ["sh", "-c",
            "tailscale status --json 2>/dev/null | jq -c '{" +
            "s:.BackendState, n:(.Self.DNSName|split(\".\")[0]), d:(.Self.DNSName|rtrimstr(\".\")), ip:(.Self.TailscaleIPs[0]//\"\")," +
            "ex:((.ExitNodeStatus.TailscaleIPs[0]//\"\")|sub(\"/.*\";\"\"))," +
            "h:(.Health//[])," +
            "p:[.Peer[]?|{n:(.DNSName|split(\".\")[0]), d:(.DNSName|rtrimstr(\".\")), ip:(.TailscaleIPs[0]//\"\")," +
            "on:.Online, ex:(.ExitNodeOption//false)}]}' 2>/dev/null"]
        stdout: StdioCollector {
            onStreamFinished: {
                const t = text.trim();
                if (!t) {
                    root.tsPresent = false; root.tsUp = false;
                    root.tsHealth = []; root.tsPeerList = [];
                    root.tsRaw = "";
                    return;
                }
                if (t === root.tsRaw) return; // identical: don't rebuild the peer rows
                root.tsRaw = t;
                try {
                    const j = JSON.parse(t);
                    root.tsPresent = true;
                    root.tsUp = j.s === "Running";
                    root.tsNode = j.n ?? "";
                    root.tsIp = j.ip ?? "";
                    root.tsDns = j.d ?? "";
                    root.tsExit = j.ex ?? "";
                    root.tsHealth = j.h ?? [];
                    root.tsPeerList = j.p ?? [];
                } catch (e) {
                    root.tsPresent = false;
                }
            }
        }
    }
    // `up`/`down` and `set` all return before the daemon has settled, so the
    // panel would show the old state until the next 5s tick without this
    Timer { id: tsSettle; interval: 700; onTriggered: tsProc.running = true }

    function tsSetUp(on) {
        Quickshell.execDetached(["tailscale", on ? "up" : "down"]);
        tsSettle.restart();
    }
    // empty ip clears it — `--exit-node=` with no value is how tailscale spells that
    function tsSetExit(ip) {
        Quickshell.execDetached(["tailscale", "set", "--exit-node=" + ip]);
        tsSettle.restart();
    }

    // per-item lists for the popout: [{name, status}]
    property var dockerList: []
    property var vmList: []
    property bool dockerRunning: false
    Process {
        id: dockerListProc
        // `docker ps` exits non-zero when the daemon is unreachable (and when
        // docker is not installed at all), so the daemon check rides along on
        // the call that was already being made rather than costing a second
        // fork every five seconds.
        command: ["sh", "-c", "docker ps --format '{{.Names}}|{{.Status}}' 2>/dev/null || echo __down__"]
        stdout: StdioCollector {
            onStreamFinished: {
                const down = text.indexOf("__down__") !== -1;
                root.dockerRunning = !down;
                root.dockerList = down ? [] : text.split("\n").filter(l => l).map(l => {
                    const i = l.indexOf("|");
                    return { name: l.slice(0, i), status: l.slice(i + 1) };
                });
            }
        }
    }
    // Stop one container from the docker popout. The name goes in as an argv
    // entry, never into a shell string. `docker stop` waits out the container's
    // grace period (up to 10s), so the row spins until it returns, then the
    // list refreshes. One Process per stop: two rows can be stopping at once.
    property var dockerStopping: []
    Component {
        id: dockerStopComp
        Process {
            property string name
            running: true
            onExited: {
                root.dockerStopping = root.dockerStopping.filter(n => n !== name);
                dockerListProc.running = true;
                destroy();
            }
        }
    }
    function dockerStop(name) {
        if (root.dockerStopping.indexOf(name) >= 0) return;
        root.dockerStopping = root.dockerStopping.concat([name]);
        dockerStopComp.createObject(root, { name: name, command: ["docker", "stop", "--", name] });
    }
    // ---- docker / vm resource use ----
    // Polled only while something shows it (the sys control center or the
    // docker/vms popout): `docker stats` takes ~2s and real CPU per run.
    // Pages count themselves in and out, so two screens cannot undo each other.
    property int statsWanted: 0
    // name -> { cpu: percent of one core, mem: bytes }
    property var dockerStats: ({})
    property var vmStats: ({})
    // first numbers in yet? Until then the tiles spin instead of showing nothing.
    // Kept after that: reopening shows the last numbers while the next poll runs.
    property bool dockerStatsReady: false
    property bool vmStatsReady: false
    readonly property var dockerTotal: sumStats(dockerStats)
    readonly property var vmTotal: sumStats(vmStats)
    function sumStats(m) {
        const t = { cpu: 0, mem: 0, n: 0 };
        for (const k in m) { t.cpu += m[k].cpu; t.mem += m[k].mem; t.n++; }
        return t;
    }
    // "8% · 350M"; "" before the first poll
    function usageText(s) {
        if (!s || s.n === 0) return "";
        const b = s.mem, g = b / 1073741824;
        const mem = g >= 1 ? g.toFixed(1) + "G" : Math.round(b / 1048576) + "M";
        return Math.round(s.cpu) + "%  ·  " + mem;
    }
    Process {
        id: dockerStatsProc
        command: ["sh", "-c", "docker stats --no-stream --format '{{.Name}}|{{.CPUPerc}}|{{.MemUsage}}' 2>/dev/null"]
        stdout: StdioCollector {
            onStreamFinished: {
                // MemUsage is "21.4MiB / 30.71GiB": the used half, units to bytes
                const unit = { B: 1, KiB: 1024, MiB: 1048576, GiB: 1073741824, kB: 1e3, MB: 1e6, GB: 1e9 };
                const m = {};
                for (const l of text.split("\n").filter(l => l)) {
                    const [name, cpu, mem] = l.split("|");
                    const u = (mem || "").split("/")[0].trim().match(/^([\d.]+)\s*(\w+)$/);
                    m[name] = { cpu: parseFloat(cpu) || 0, mem: u ? parseFloat(u[1]) * (unit[u[2]] || 1) : 0, n: 1 };
                }
                root.dockerStats = m;
                root.dockerStatsReady = true;
            }
        }
    }
    // qemu has no stats command of its own: cpu ticks and RSS straight from /proc,
    // cpu as the tick delta between two polls (ps %cpu is a lifetime average)
    property var vmTicks: ({})
    Process {
        id: vmStatsProc
        command: ["sh", "-c",
            "for p in $(pgrep 'qemu-system-'); do " +
            "n=$(tr '\\0' '\\n' < /proc/$p/cmdline 2>/dev/null | " +
            "awk '$0==\"-name\"{getline;sub(/^guest=/,\"\");sub(/,.*/,\"\");print;f=1;exit} END{if(!f)print \"qemu\"}'); " +
            "t=$(awk '{print $14+$15}' /proc/$p/stat); r=$(awk '/^VmRSS/{print $2}' /proc/$p/status); " +
            "echo \"$n|$t|$r\"; done"]
        stdout: StdioCollector {
            onStreamFinished: {
                const now = Date.now(), m = {}, ticks = {}, prevTicks = root.vmTicks;
                for (const l of text.split("\n").filter(l => l)) {
                    const [name, t, rss] = l.split("|");
                    ticks[name] = { t: Number(t), at: now };
                    const prev = root.vmTicks[name];
                    // 100 ticks a second (USER_HZ); the first poll has no delta yet
                    const cpu = prev ? (Number(t) - prev.t) / ((now - prev.at) / 1000) : 0;
                    m[name] = { cpu: Math.max(0, cpu), mem: Number(rss) * 1024, n: 1 };
                }
                root.vmTicks = ticks;
                root.vmStats = m;
                // the first poll has no cpu delta yet, so it does not count as numbers in
                if (Object.keys(prevTicks).length > 0 || text.trim() === "") root.vmStatsReady = true;
            }
        }
    }
    Timer {
        interval: 5000; repeat: true; triggeredOnStart: true
        running: root.statsWanted > 0
        onTriggered: {
            if (root.dockerRunning) dockerStatsProc.running = true;
            vmStatsProc.running = true;
        }
    }

    Process {
        id: vmListProc
        // qemu VM names from -name (libvirt sets guest=X); nameless qemu shows "qemu"
        command: ["sh", "-c",
            "for p in $(pgrep 'qemu-system-'); do " + // comm match, not -f: cmdline text (libvirt caps probes, greps) is not a VM
            "tr '\\0' '\\n' < /proc/$p/cmdline 2>/dev/null | " +
            "awk '$0==\"-name\"{getline;sub(/^guest=/,\"\");sub(/,.*/,\"\");print;f=1;exit} END{if(!f)print \"qemu\"}'; " +
            "done"]
        stdout: StdioCollector {
            onStreamFinished: root.vmList = text.split("\n").filter(l => l)
                .map(n => ({ name: n, status: "running" }))
        }
    }

    // ---- network ----
    // Quickshell.Networking (NetworkManager backend, present on every host via
    // common.txt) replaces a 5s `ip route` + `jq` + `iw` fork. It carries SSID,
    // signal, security and connect/disconnect, but NOT an address:
    // NetworkDevice.address is the MAC. So the IP still needs a probe, and since
    // it only ever renders inside a popout it runs on device change, not on a timer.
    property bool netPanelPopout: false
    property bool lcarsNetPanel: false
    readonly property bool netPanelOpen: netPanelPopout || lcarsNetPanel

    readonly property var netDevice: {
        const devs = Networking.devices?.values ?? [];
        let wifi = null;
        for (const d of devs) {
            if (!d.connected) continue;
            if (d.type === DeviceType.Wired) return d;   // wired owns the route when both are up
            if (!wifi) wifi = d;
        }
        return wifi;
    }
    readonly property var wifiDevice: {
        const devs = Networking.devices?.values ?? [];
        for (const d of devs) if (d.type === DeviceType.Wifi) return d;
        return null;
    }
    readonly property var wifiNetwork: {
        const nets = wifiDevice?.networks?.values ?? [];
        for (const n of nets) if (n.connected) return n;
        return null;
    }
    // connected first, then saved, then by strength
    readonly property var wifiList: {
        const nets = (wifiDevice?.networks?.values ?? []).slice();
        nets.sort((a, b) => (b.connected - a.connected)
                         || (b.known - a.known)
                         || (b.signalStrength - a.signalStrength));
        return nets;
    }

    readonly property bool netUp: Networking.connectivity === NetworkConnectivity.Full
    property string netIp: ""
    readonly property string netText: {
        if (!netDevice) return "down";
        if (netDevice.type === DeviceType.Wifi)
            return "W: " + (wifiNetwork?.name ?? "?") + " " + netIp;
        return "E: " + netIp;
    }
    readonly property string netLabel: {
        if (!netDevice) return "off";
        return netDevice.type === DeviceType.Wifi ? (wifiNetwork?.name ?? "wifi") : "eth";
    }
    // Icon names, not glyphs — see common/Icon.qml.
    readonly property string netIcon: {
        if (!netDevice) return "wifi-strength-off-outline";
        if (netDevice.type === DeviceType.Wired) return "ethernet";
        const s = wifiNetwork?.signalStrength ?? 0;
        if (s >= 0.75) return "wifi-strength-4";
        if (s >= 0.5) return "wifi-strength-3";
        if (s >= 0.25) return "wifi-strength-2";
        if (s > 0) return "wifi-strength-1";
        return "wifi-strength-outline";
    }

    onNetDeviceChanged: ipProc.running = true
    Process {
        id: ipProc
        command: ["sh", "-c", "ip -4 -o addr show " + (root.netDevice?.name ?? "lo")
            + " 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -1"]
        stdout: StdioCollector { onStreamFinished: root.netIp = text.trim() }
    }

    // Scanning is only worth its power draw while somebody is looking at the list.
    // scannerEnabled is a request, not a mode: the backend clears it once the
    // scan finishes and NetworkManager then prunes its AP list down to the one
    // it is associated with, so it has to be re-asserted while the list is on
    // screen. Off the rest of the time — continuous scanning is real battery draw.
    onNetPanelOpenChanged: {
        if (wifiDevice) wifiDevice.scannerEnabled = netPanelOpen;
        if (netPanelOpen) ipProc.running = true;
    }
    Timer {
        interval: 8000
        running: root.netPanelOpen && root.wifiDevice !== null
        repeat: true
        triggeredOnStart: true
        onTriggered: root.wifiDevice.scannerEnabled = true
    }

    // Saved PSK plus a QR of it. nmcli reads the secret with no prompt (polkit
    // allows it for the active session). qrencode is optional; the QR hides
    // without it rather than erroring.
    property string secretSsid: ""
    property string secretPsk: ""
    property string qrPath: ""
    property string qrPending: ""
    property bool hasQrencode: false

    Process {
        running: true
        command: ["sh", "-c", "command -v qrencode >/dev/null 2>&1"]
        onExited: code => root.hasQrencode = code === 0
    }
    Process {
        id: secretProc
        stdout: StdioCollector {
            onStreamFinished: {
                root.secretPsk = text.trim();
                root.makeQr();
            }
        }
    }
    Process { id: qrProc; onExited: code => { if (code === 0) root.qrPath = root.qrPending; } }

    function loadSecret(ssid) {
        secretPsk = "";
        qrPath = "";
        secretSsid = ssid;
        if (!ssid) return;
        secretProc.running = false;
        secretProc.command = ["nmcli", "-s", "-g", "802-11-wireless-security.psk",
            "connection", "show", ssid];
        secretProc.running = true;
    }
    function makeQr() {
        if (!secretSsid) return;
        // the WIFI: URI is delimited by ; and :, so those have to be escaped in
        // the SSID and the key or a network named "a;b" produces a broken code
        const esc = s => s.replace(/([\\;,:"])/g, "\\$1");
        const uri = "WIFI:T:" + (secretPsk ? "WPA" : "nopass") + ";S:" + esc(secretSsid)
            + ";P:" + esc(secretPsk) + ";;";
        qrPending = (Quickshell.env("XDG_RUNTIME_DIR") || "/tmp") + "/qs-wifi-qr.png";
        qrProc.running = false;
        qrProc.command = ["qrencode", "-o", qrPending, "-s", "6", "-m", "2", "--", uri];
        qrProc.running = true;
    }

    // disk free on /
    Process {
        id: diskProc
        // one df for both: "214G  81%"
        command: ["sh", "-c", "df -h --output=avail,pcent / | tail -1"]
        stdout: SplitParser {
            onRead: data => {
                const [avail, pcent] = data.trim().split(/\s+/);
                root.diskFree = avail || "";
                root.diskUsed = (parseInt(pcent) || 0) / 100;
            }
        }
    }
    Timer {
        interval: 5000; running: true; repeat: true; triggeredOnStart: true
        onTriggered: {
            tsProc.running = true;
            dockerListProc.running = true;
            vmListProc.running = true;
            nightProbe.running = true;
        }
    }
    Timer {
        interval: 60000; running: true; repeat: true; triggeredOnStart: true
        onTriggered: diskProc.running = true
    }
}
