package main

// Screen power: `archangel mon dpms on|off|status`.
//
// The daemon owns the fact "the screens were turned off on purpose". It lives
// in one runtime file, screens-off, that exists exactly while the screens are
// off by our hand. A file, not daemon memory, so the CLI can fall back to doing
// the whole job itself when no daemon is up and both still agree. Whoever
// dispatches (daemon or fallback CLI) writes it, and `on` removes it.
//
// Goes through the daemon's socket (the "dpms on|off" line, see extbright.go)
// so the daemon can mark the modeset and mute its kernel check around it.

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

const dpmsRecord = "screens-off"

// Lua form: under the Lua config the classic `dispatch dpms off` silently does
// nothing (rc 0), and a bare "off" string is a per-monitor toggle.
func dpmsLua(on bool) string {
	return `hl.dsp.dpms({ action = "` + onOff(on) + `" })`
}

// screensOff reports whether the screens were turned off on purpose.
func screensOff() bool {
	_, err := os.Stat(runtimePath(dpmsRecord))
	return err == nil
}

// dpmsDispatch is the one place DPMS is sent to Hyprland.
func dpmsDispatch(on bool) error {
	out, err := exec.Command("hyprctl", "dispatch", dpmsLua(on)).CombinedOutput()
	// hyprctl exits 0 on a dispatch Hyprland refused: the text says so
	if err != nil || strings.HasPrefix(string(out), "error") {
		return fmt.Errorf("hyprctl dispatch dpms %s: %v %s", onOff(on), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// dpmsMu serialises changes: hypridle can fire on-resume and after_sleep_cmd
// for one wake, and two settles must not interleave.
var dpmsMu sync.Mutex

// dpmsDo does the whole job in this process. off: record, then dispatch (a
// failed dispatch takes the record back, so it never lies). on: dispatch, clear
// the record, then settle and apply, because externals reconnect one at a time
// after standby and a layout applied mid-reconnect is keyed on the wrong set.
func dpmsDo(e monEnv, action string) error {
	dpmsMu.Lock()
	defer dpmsMu.Unlock()
	switch action {
	case "off":
		if err := runtimeWrite(dpmsRecord, "off\n"); err != nil {
			return err
		}
		kTouch()
		if err := dpmsDispatch(false); err != nil {
			os.Remove(runtimePath(dpmsRecord))
			return err
		}
		logf("dpms: off")
	case "on":
		err := dpmsDispatch(true)
		os.Remove(runtimePath(dpmsRecord)) // even if the dispatch failed: a stale "off" would mute hotplug for good
		kTouch()
		logf("dpms: on (err=%v)", err)
		monSettleApply(e, "archangel mon dpms on")
		return err
	default:
		return fmt.Errorf("mon dpms: want on|off|status, got %q", action)
	}
	return nil
}

func dpmsCmd(action string) error {
	switch action {
	case "status":
		fmt.Println(onOff(!screensOff()))
		return nil
	case "on", "off":
		// the daemon, when it is up; otherwise this process does it itself
		if daemon, err := extAsk("dpms " + action); daemon {
			return err
		}
		return dpmsDo(realMonEnv(), action)
	}
	return fmt.Errorf("mon dpms: want on|off|status, got %q", action)
}
