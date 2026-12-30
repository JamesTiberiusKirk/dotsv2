package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

// The pogo-pin keyboard enumerates as USB 0b05:1bf2 when docked (covering
// eDP-2) and falls back to Bluetooth (0b05:1bf3) when lifted off. The ids live
// in the host's config (input.duo_kbd); on a host without it none of the
// keyboard code below runs.
func docked() bool {
	k := cfg().Input.DuoKbd
	return k.Vendor != "" && usbPresent("", k.Vendor, k.Product)
}

func read(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// watch applies the dock state, then polls for changes. udev would be the
// event-driven option, but `udevadm monitor` delivers nothing to an
// unprivileged process, and this costs one directory glob per second.
// Two independent signals, deliberately not merged: the screen follows physical
// placement (USB only), while the Fn layer follows the keyboard being reachable
// at all — it is just as usable over bluetooth, and was dead there before.
func watch() error {
	// (main has already run migrateState and loaded the config)
	// before the slow start below, so an install during it is noticed too
	exe, _ := os.Executable()
	bin, _ := stampOf(exe)
	update := binWatch{running: bin, last: bin}
	// Held for the life of the process: closing it releases the flock.
	lock, err := lockSession()
	if err != nil {
		return err
	}
	defer lock.Close()

	// One owner for every external monitor's brightness: the CLI fires intents
	// at this socket and the worker applies the latest per monitor. See
	// extbright.go for why a daemon rather than a per-process flock.
	go extServe()
	// Hotplug: settle, re-apply the layout, repaint the wallpaper. See hotplug.go.
	go hotplugServe()
	// Kernel check: does the kernel agree with the rules? See kwatch.go.
	go kwatch(realMonEnv())
	// Keyboard work (dock polling, handshake, Fn reader, backlight, sleep
	// blanking) exists only where the config has the input section.
	kb := cfg().InputOn()
	dock, kbd := kbdBoot(kb)

	orient, stable := orientNormal, 0
	exts := externalsConnected()
	cfgStamp := cfgMtimes()

	for range time.Tick(time.Second) {
		// Hyprland exiting takes its runtime directory with it. Without this
		// check the daemon ran on for days against a dead socket, failing every
		// reassert and sharing state files with the next session's instance.
		if !sessionAlive() {
			logf("watch: session gone, exiting")
			return nil
		}
		if kb {
			dock, kbd = kbdPoll(dock, kbd)
		}
		if autoRotate() { // false unless mon.autorotate: the accelerometer is never read otherwise
			orient, stable = followOrientation(orient, stable)
		}
		// a monitor came or went: the DDC map is stale until re-detected
		if now := externalsConnected(); now != exts {
			logf("externals: %q", now)
			// Never wait on the worker: with a full queue (a hung ddcutil
			// behind it) this loop would stop, and with it the session check
			// above. exts stays as it was, so the next second asks again.
			if srv := extSrv.Load(); srv == nil {
				exts = now
			} else {
				select {
				case srv.reqs <- extReq{refresh: true}:
					exts = now
				default:
				}
			}
		}
		cfgStamp = cfgFollow(cfgStamp)
		touchpadSync()
		publish()
		if now, ok := stampOf(exe); update.ready(now, ok) && !reloadSelf(exe) {
			update.running = now // it does not work: wait for the next install
		}
	}
	return nil
}

// Seams for the tests: the effects the keyboard half of the daemon has.
var (
	startSleepWatch = func() { go watchSleep() }
	applyDockFn     = applyDock
	applyKbdFn      = applyKbd
)

// kbdBoot is the keyboard half of the daemon's start. With the input section
// off it does nothing at all: no sleep watcher, no handshake, no reader, no
// backlight file.
//
// At boot, archangel watch starts on hyprland.start before USB has necessarily
// finished enumerating the pogo-pin keyboard: a snapshot taken too early
// reads undocked even when it's sitting docked, and since the state never
// changes afterward the poll loop has nothing to correct. Wait for two
// consecutive agreeing reads before trusting the initial state.
func kbdBoot(on bool) (dock, kbd bool) {
	if !on {
		return false, false
	}
	startSleepWatch()
	dock = docked()
	for i := 0; i < 5; i++ {
		time.Sleep(500 * time.Millisecond)
		now := docked()
		if now == dock {
			break
		}
		dock = now
	}
	kbd = kbdPresent()
	logf("watch: start docked=%v keyboard=%v override=%q", dock, kbd, screenOverride())
	applyDockFn(dock)
	applyKbdFn(kbd)
	return dock, kbd
}

// kbdPoll is one tick of keyboard watching. Two independent signals: the
// screen follows physical placement (docked), the Fn layer follows the
// keyboard being reachable at all.
func kbdPoll(dock, kbd bool) (bool, bool) {
	if now := docked(); now != dock {
		dock = now
		// Moving the keyboard is a fresh statement of intent, so it retires
		// any manual override: otherwise an `archangel mon screen on` from last
		// week silently outranks the dock state forever.
		if prev := screenOverride(); prev != "" {
			setScreenOverride("")
			logf("dock: docked=%v, clearing override=%q", dock, prev)
		}
		if touchpadOn() {
			touchpadClear()
			logf("dock: docked=%v, leaving touchpad mode", dock)
		}
		logf("dock: docked=%v", dock)
		applyDockFn(dock)
		// Being placed on or lifted off the panel resets the keyboard's Fn
		// layer even when the bluetooth link never drops, so there is no
		// appear/disappear transition to catch it: re-init here too.
		applyKbdFn(kbdPresent())
	}
	if now := kbdPresent(); now != kbd {
		kbd = now
		logf("keyboard: present=%v", kbd)
		applyKbdFn(kbd)
	}
	return dock, kbd
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// applyDock re-runs monitors.lua, which reads the dock state itself; an override
// latched by `archangel mon screen` still outranks it there.
func applyDock(docked bool) {
	if ov := screenOverride(); ov != "" {
		logf("dock: docked=%v but override=%q holds", docked, ov)
	}
	if err := applyMonitors(); err != nil {
		logf("error: dock docked=%v: %v", docked, err)
		fmt.Fprintln(os.Stderr, "archangel:", err)
	}
}

// applyKbd re-runs the init the keyboard forgets every time it re-appears, on
// either transport. Without it the Fn row emits nothing at all.
func applyKbd(present bool) {
	if !present {
		return
	}
	if err := kbdHandshake(); err != nil {
		fmt.Fprintln(os.Stderr, "archangel: keyboard handshake:", err)
		return
	}
	// raw set: restoring the stored level is not a user change, no OSD
	if err := setKbdBacklight(kbdLevel()); err != nil {
		fmt.Fprintln(os.Stderr, "archangel: keyboard backlight:", err)
	}
	// One reader at a time: applyKbd also runs on dock changes, and a second
	// reader on the same node would double every keypress.
	if readerRunning.CompareAndSwap(false, true) {
		go func() {
			defer readerRunning.Store(false)
			readKbdKeys()
		}()
	}
}

var readerRunning atomic.Bool

// followOrientation rotates only after the machine has agreed with itself for
// a couple of polls — a single sample flips while the lid is still moving.
func followOrientation(current orientation, stable int) (orientation, int) {
	now, err := detectOrientation()
	if err != nil || now == orientUnknown || now == current {
		return current, 0
	}
	if stable++; stable < 2 {
		return current, stable
	}
	if err := applyOrientation(now); err != nil {
		fmt.Fprintln(os.Stderr, "archangel:", err)
		return current, 0
	}
	return now, 0
}

// watchSleep blanks the keyboard backlight for suspend and brings it back
// after. The backlight is a vendor HID feature report — there is no LED
// device for the kernel to switch off at sleep, so a lit keyboard stayed lit
// with the lid shut. elogind announces both edges on the system bus
// (PrepareForSleep true/false); a filtered dbus-monitor sits on that one
// signal, idle between events. On the way back up the keyboard is treated as
// freshly appeared: the firmware forgets its init across suspend and the Fn
// row goes dead without the handshake, so applyKbd re-runs the lot — which
// also restores the stored level, without touching it or flashing the OSD.
func watchSleep() {
	for {
		cmd := exec.Command("dbus-monitor", "--system",
			"type='signal',interface='org.freedesktop.login1.Manager',member='PrepareForSleep'")
		out, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			sleepMon.Store(cmd.Process)
		}
		if err != nil {
			logf("sleep watch: %v", err)
			time.Sleep(10 * time.Second)
			continue
		}
		sc := bufio.NewScanner(out)
		// The signal arrives twice per edge (logged 2026-10-01 09:37:59 and
		// 09:38:00 for one resume; cause not traced). Edges alternate, so a
		// repeat of the last one is always the duplicate.
		last := ""
		for sc.Scan() {
			line := sc.Text()
			edge := ""
			if strings.Contains(line, "boolean true") {
				edge = "sleep"
			} else if strings.Contains(line, "boolean false") {
				edge = "resume"
			}
			if edge == "" || edge == last {
				continue
			}
			last = edge
			switch {
			case strings.Contains(line, "boolean true"):
				logf("sleep: blanking keyboard backlight")
				if err := setKbdBacklight(0); err != nil {
					logf("sleep: backlight off: %v", err)
				}
			case strings.Contains(line, "boolean false"):
				logf("resume: re-initialising keyboard")
				applyKbd(kbdPresent())
			}
		}
		cmd.Wait()
		// the bus daemon restarting takes the monitor with it; come back
		logf("sleep watch: dbus-monitor exited, restarting")
		time.Sleep(5 * time.Second)
	}
}
