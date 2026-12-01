package main

// Hotplug: Hyprland has no config event for a monitor coming or going.
// monitoradded and monitorremoved only ever appear on the event socket, so
// without a listener nothing reacts to plugging a monitor in: a new output
// lands wherever Hyprland auto-placed it, and awww paints it black (it never
// back-fills the image it shows everywhere else). This is the listener, a
// goroutine of `archangel watch`.
//
// The decisions (which lines count, when a burst is over, when the kernel's
// connected set has held still, whether to ignore it all) are plain functions
// so tests need neither a clock nor a socket.

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Hyprland emits both monitoradded and monitoraddedv2 for one plug, and the
// layout apply itself moves outputs around; the debounce collapses the burst
// into a single reaction.
const hotplugDebounce = 500 * time.Millisecond

// Settle: externals in standby drop HPD exactly like an unplug and come back
// one at a time, seconds apart, after a wake. A layout applied in the gap is
// keyed on the wrong set of screens (2026-10-10: MSI-only profile ran
// mid-reconnect and its 4K@240 took the pipes the Acer needed). Wait until the
// kernel's connected set holds still for 3s, max 15s.
const (
	settleStill = 3
	settleMax   = 15
)

// isMonitorEvent reports whether a socket2 line ("name>>data") is a monitor
// coming or going, either spelling.
func isMonitorEvent(line string) bool {
	name, _, _ := strings.Cut(line, ">>")
	switch name {
	case "monitoradded", "monitoraddedv2", "monitorremoved", "monitorremovedv2":
		return true
	}
	return false
}

// debounce fires once, window after the last event of a burst.
type debounce struct {
	window  time.Duration
	pending bool
	last    time.Time
}

func (d *debounce) event(now time.Time) { d.pending, d.last = true, now }

// wait is how long until the burst is over, 0 and false when nothing is pending.
func (d *debounce) wait(now time.Time) (time.Duration, bool) {
	if !d.pending {
		return 0, false
	}
	return max(d.window-now.Sub(d.last), 0), true
}

// fire consumes the pending reaction if the burst is over.
func (d *debounce) fire(now time.Time) bool {
	if w, ok := d.wait(now); ok && w == 0 {
		d.pending = false
		return true
	}
	return false
}

// settled waits for sample() to return the same value settleStill times in a
// row, one sample per second, at most limit seconds. It reports how many
// seconds it waited and whether it got there (false = gave up and applies
// anyway: a flapping cable should not block the layout forever).
func settled(sample func() string, sleep func(time.Duration), still, limit int) (int, bool) {
	prev, run := sample(), 0
	for i := 1; i <= limit; i++ {
		sleep(time.Second)
		cur := sample()
		if cur == prev {
			run++
		} else {
			run, prev = 0, cur
		}
		if run >= still {
			return i, true
		}
	}
	return limit, false
}

// connectedSet is every connector's status text, in glob order: it changes when
// anything is plugged, unplugged or flaps.
func connectedSet(root string) string {
	paths, _ := filepath.Glob(root + "/sys/class/drm/card*-*/status")
	sort.Strings(paths)
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(read(p))
	}
	return b.String()
}

// anyDark reports whether any output has DPMS off. DPMS off makes the dock
// drop the HDMI monitor, which arrives as a monitorremoved. Re-applying the
// layout then modesets every output and wakes the screens. So hotplug is
// ignored while any output is dark; `archangel mon dpms on` re-applies once the
// screens come back.
func anyDark(mons []hyprMon) bool {
	for _, m := range mons {
		if m.DpmsStatus != nil && !*m.DpmsStatus {
			return true
		}
	}
	return false
}

// stuckMonitors lists outputs the compositor holds enabled at 0x0. A monitor
// the kernel refused to light (atomic commit EINVAL, seen after waking from
// DPMS) stays "enabled" at 0x0 until Hyprland restarts: no rule change revives
// it, and it breaks everything that draws on every output (grim, wayfreeze,
// awww).
func stuckMonitors(mons []hyprMon) []string {
	var out []string
	for _, m := range mons {
		if !m.Disabled && m.Width == 0 {
			out = append(out, m.Name+": "+m.Description)
		}
	}
	return out
}

// checkStuck says so, instead of a silent black screen. The wait lets the
// modeset settle first. The fix is a Hyprland restart, which deletes
// Hyprland's log, so the evidence is kept before anyone gets the chance.
func checkStuck(e monEnv, caller string) {
	time.Sleep(time.Second)
	mons, err := liveMonitors(true)
	if err != nil {
		return
	}
	stuck := strings.Join(stuckMonitors(mons), "\n")
	if stuck == "" {
		return
	}
	logf("stuck: %s", strings.ReplaceAll(stuck, "\n", "; "))
	snap := filepath.Join(e.state, "hypr/stuck", time.Now().Format("2006-01-02_150405"))
	if err := os.MkdirAll(snap, 0755); err != nil {
		logf("stuck: snapshot dir: %v", err)
	}
	put := func(name, s string) { os.WriteFile(filepath.Join(snap, name), []byte(s), 0644) }
	put("stuck", stuck+"\ncaller: "+caller+"\n")
	put("hyprland.log", tailLines(filepath.Join(e.run, "hypr", os.Getenv("HYPRLAND_INSTANCE_SIGNATURE"), "hyprland.log"), 3000))
	mout, _ := exec.Command("hyprctl", "monitors", "all").CombinedOutput()
	put("monitors", string(mout))
	var drm strings.Builder
	dirs, _ := filepath.Glob(e.root + "/sys/class/drm/card*-*")
	sort.Strings(dirs)
	for _, d := range dirs {
		modes, _, _ := strings.Cut(read(d+"/modes"), "\n")
		drm.WriteString(filepath.Base(d) + " " + read(d+"/status") + " " + read(d+"/enabled") + " " + modes + "\n")
	}
	put("drm", drm.String())
	put("archangel.log", tailLines(logPath(), 300))
	exec.Command("notify-send", "-u", "critical", "monitor stuck",
		stuck+"\nreplug its cable, or restart Hyprland\nlogs: "+snap).Run()
}

// tailLines is the last n lines of a file, "" if unreadable.
func tailLines(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := layoutLines(string(b))
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return joinLines(lines)
}

// hotplugIgnored: our own record of "turned off on purpose" first, and
// hyprctl only when there is none. The record is ours and cannot lie; hyprctl
// has been caught lying about screen state (2026-09-22: it said on while the
// kernel had the screen off). It stays as the fallback for screens that went
// dark without us (a dock dropping out, a DPMS set by something else).
func hotplugIgnored() bool {
	if screensOff() {
		return true
	}
	mons, err := liveMonitors(false)
	return err == nil && anyDark(mons)
}

// hotplugReact is what one plug or unplug costs: settle, apply, stuck check,
// then repaint. --current re-applies the wallpaper in use to every output,
// cold (no transition), which is the only way the new one stops being black.
func hotplugReact(e monEnv) {
	if hotplugIgnored() {
		logf("hotplug: ignored, screens are off")
		return
	}
	// asked again after the settle: idle can turn the screens off inside it,
	// and the apply would wake them with the record still saying off
	if !monSettleApplyUnless(e, "archangel watch hotplug", hotplugIgnored) {
		logf("hotplug: dropped, the screens went off during the settle")
		return
	}
	wp := filepath.Join(os.Getenv("HOME"), ".scripts/menu/common/wallpaper.sh")
	if err := exec.Command("timeout", "30", wp, "--current").Run(); err != nil {
		logf("hotplug: wallpaper: %v", err)
	}
}

// monSettleApply is what the old layout shell script did with no argument: wait for the
// connected set to hold still, apply, then check for a stuck monitor.
func monSettleApply(e monEnv, caller string) { monSettleApplyUnless(e, caller, nil) }

// monSettleApplyUnless: as monSettleApply, but skip (asked after the settle)
// can call the apply off. Reports whether it applied.
func monSettleApplyUnless(e monEnv, caller string, skip func() bool) bool {
	defer kSettling()() // the kernel check stays out until this is over
	secs, ok := settled(func() string { return connectedSet(e.root) }, time.Sleep, settleStill, settleMax)
	if !ok {
		logf("hotplug: connected set still moving after %ds, applying anyway", secs)
	}
	if skip != nil && skip() {
		return false
	}
	monApply(e) // logs and notifies on failure; the stuck check is worth running anyway
	checkStuck(e, caller)
	return true
}

// hotplugServe listens on Hyprland's event socket until the session ends.
// Reconnects if the socket drops. Events are only a nudge, so a full channel
// drops them: one pending reaction already covers any number of events.
func hotplugServe() {
	e := realMonEnv()
	nudge := make(chan struct{}, 1)
	go func() {
		for {
			if !sessionAlive() {
				return
			}
			if err := hotplugRead(nudge); err != nil {
				logf("hotplug: event socket: %v", err)
			}
			time.Sleep(2 * time.Second)
		}
	}()
	var d debounce
	d.window = hotplugDebounce
	for {
		var timeout <-chan time.Time
		if w, ok := d.wait(time.Now()); ok {
			timeout = time.After(w)
		}
		select {
		case <-nudge:
			d.event(time.Now())
		case <-timeout:
			if d.fire(time.Now()) {
				hotplugReact(e)
			}
		}
	}
}

// hotplugRead blocks reading one connection of the event socket.
func hotplugRead(nudge chan<- struct{}) error {
	dir, err := sessionDir()
	if err != nil {
		return err
	}
	c, err := net.Dial("unix", filepath.Join(dir, ".socket2.sock"))
	if err != nil {
		return err
	}
	defer c.Close()
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		if isMonitorEvent(sc.Text()) {
			select {
			case nudge <- struct{}{}:
			default:
			}
		}
	}
	return sc.Err()
}
