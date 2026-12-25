// archangel: the per-Hyprland-session host daemon and its CLI. It began as `duo`
// for the Zenbook Duo (binstar) and now runs on every host; what a host gets is
// decided by ~/.config/archangel/<hostname>.yaml (see config.go). Session-scoped:
// started by hypr base.lua, talks to the compositor via `hyprctl eval` (the lua
// parser rejects `hyprctl keyword`). No root: the backlight writes need the
// video group (install.sh adds it).
//
// The command tree is in usage() below and in the routes table.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// route is one leaf of the command tree. fn gets the words after the route.
type route struct {
	fn     func(a []string) error
	notify bool // may change published state: poke the daemon afterwards
	input  bool // needs the input section (the Duo's keyboard)
}

func at(a []string, i int) string {
	if len(a) > i {
		return a[i]
	}
	return ""
}

// routes is the whole tree. Tests swap the fn of an entry to see what a
// command line reaches without running its effects.
var routes = map[string]*route{
	"watch":           {fn: func(a []string) error { return watch() }},
	"status":          {fn: func(a []string) error { return status() }},
	"mon conf":        {fn: func(a []string) error { return monConf(at(a, 0)) }},
	"mon apply":       {fn: monApplyCmd},
	"mon save":        {fn: func(a []string) error { return monSave(realMonEnv()) }},
	"mon scale":       {fn: monScaleCmd},
	"mon dpms":        {fn: func(a []string) error { return dpmsCmd(at(a, 0)) }},
	"mon input":       {fn: inputCmd, notify: true},
	"mon bright":      {fn: func(a []string) error { return brightnessCmd(at(a, 0), at(a, 1), at(a, 2)) }, notify: true},
	"mon screen":      {fn: func(a []string) error { return screenLatched(at(a, 0)) }, notify: true},
	"mon layout":      {fn: func(a []string) error { return layoutCmd(at(a, 0)) }, notify: true},
	"mon rotate":      {fn: func(a []string) error { return rotateCmd(at(a, 0)) }, notify: true},
	"mon autorotate":  {fn: func(a []string) error { return autoRotateCmd(at(a, 0)) }, notify: true},
	"mon orientation": {fn: func(a []string) error { return orientationCmd() }},
	"mon touchpad":    {fn: func(a []string) error { return touchpadCmd(at(a, 0)) }, notify: true},
	"input kbd":       {fn: func(a []string) error { return kbdCmd(at(a, 0), at(a, 1)) }, notify: true, input: true},
}

func monApplyCmd(a []string) error {
	// no daemon needed: startup runs this before the daemon may be up.
	// --settle is the old no-argument script: wait out a moving connected
	// set, apply, check for a stuck monitor.
	if at(a, 0) == "--settle" {
		monSettleApply(realMonEnv(), "archangel mon apply --settle")
		return nil
	}
	return monApply(realMonEnv())
}

func monScaleCmd(a []string) error {
	if at(a, 0) == "" || at(a, 1) == "" {
		return fmt.Errorf("mon scale: want <output> <scale>")
	}
	return monScale(realMonEnv(), a[0], a[1])
}

// lookup finds the longest route (three words, then two, then one) that
// starts args.
func lookup(args []string) (key string, r *route, rest []string) {
	for n := min(3, len(args)); n >= 1; n-- {
		k := strings.Join(args[:n], " ")
		if r := routes[k]; r != nil {
			return k, r, args[n:]
		}
	}
	return "", nil, nil
}

func main() { os.Exit(run(os.Args[1:])) }

// run is main with the exit code returned: 0 ok, 1 failed, 2 usage.
func run(args []string) int {
	key, r, rest := lookup(args)
	if r == nil {
		// a known domain with a word it does not have: one line. Anything else
		// (nothing at all, or a removed spelling like `brightness`): the usage.
		if len(args) > 0 && (args[0] == "mon" || args[0] == "input") {
			what := strings.Join(args[:min(len(args), 2)], " ")
			fmt.Fprintf(os.Stderr, "archangel: unknown command %q (run archangel with no arguments for the list)\n", what)
			return 1
		}
		usage()
		return 2
	}
	daemon := key == "watch"
	if daemon {
		migrateState(stateRoot()) // before anything reads or creates state, the config error log included
	}
	if err := bootConfig(cfgDir(), cfgHostname(), daemon, key == "mon conf"); err != nil {
		// stdout stays empty: `mon conf --hypr` failing is what makes the
		// Hyprland shim fall back to monitors-legacy.lua
		fmt.Fprintln(os.Stderr, "archangel:", err)
		return 1
	}
	if r.input && !cfg().InputOn() {
		fmt.Fprintf(os.Stderr, "archangel: %s: this host has no input section in its config (%s)\n",
			key, filepath.Join(cfgDir(), cfgHostname()+".yaml"))
		return 1
	}
	if err := r.fn(rest); err != nil {
		fmt.Fprintln(os.Stderr, "archangel:", err)
		return 1
	}
	if r.notify {
		// anything that may have changed state: let the daemon republish now
		notifyDaemon()
	}
	return 0
}

// notifyCritical is a seam so the tests do not pop real notifications.
var notifyCritical = func(title, body string) {
	exec.Command("notify-send", "-u", "critical", title, body).Run()
}

// bootConfig loads the config once for this process. What a broken config does
// depends on who is asking:
//   - `mon conf` (strict) fails with nothing on stdout. That is what makes the
//     Hyprland shim fall back to monitors-legacy.lua, so the screens still get
//     rules, from the last implementation that needed no config.
//   - the daemon logs it, shows one critical notification naming the file and
//     line, and carries on with the built-in defaults.
//   - every other command warns on stderr and carries on with the defaults too.
//     Failing instead would kill the brightness keys and stop the idle ladder
//     turning the screens off, over a typo in a file those commands barely read.
func bootConfig(dir, host string, daemon, strict bool) error {
	c, err := loadConfig(dir, host)
	if err != nil {
		if strict {
			return err
		}
		if daemon {
			logf("config: %v: running on the built-in defaults", err)
			notifyCritical("archangel: config error", err.Error()+"\nRunning on the built-in defaults (mon only) until fixed and restarted.")
		} else {
			fmt.Fprintf(os.Stderr, "archangel: config: %v (using the built-in defaults)\n", err)
		}
		d := cfgDefaults()
		c = &d
	}
	setCfg(c)
	return nil
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: archangel <command>
  watch                          run the host daemon (one per session)
  status

display (always on)
  mon conf [--hypr]              the monitor rules for what is plugged in now (pure; --hypr prints Lua)
  mon apply [--settle]           re-run monitors.lua inside Hyprland; --settle first waits until the
                                 connected set holds still, then checks for a stuck monitor
  mon save                       record what is on screen as this monitor set's saved layout
  mon scale <output> <n>         change one output's scale, shift what is attached to it, apply
  mon dpms on|off|status         screens off on purpose (the daemon records it); on also settles and applies

screens shared between machines (monitors with mon.inputs; see plan-kvm.md)
  mon input status               "<connector> <identity> <host|?>" per configured monitor
  mon input <connector|all> <host>   show that host's input on one monitor or every monitor
  mon input here                 every screen to this machine
  mon input next                 every screen to the next host in config order
  mon input toggle               away when every screen is here, else back here

brightness
  mon bright up|down             no target: locked moves every monitor, unlocked moves the focused one
  mon bright set <n> [top|bottom|all|<connector>]
  mon bright get                 "<top> <bottom>" percent, bottom -1 if absent
  mon bright ext                 "<connector> <pct>" per external DDC monitor
  mon bright refresh             daemon re-detects externals and re-reads them
  mon bright sync on|off|status  lock every monitor together (keys included)

Zenbook Duo panels (hosts with mon.panels)
  mon screen on|off|toggle       bottom panel latch (not dpms), cleared next time the keyboard moves
  mon screen auto|status         drop the latch, follow the keyboard again / print on|off
  mon layout stacked|mirror|mirror-flip|top-only
  mon rotate auto|normal|left-up|right-up|bottom-up
  mon autorotate on|off|status   follow the accelerometer (needs mon.autorotate in the config)
  mon orientation                accelerometer + hinge angles + detected orientation
  mon touchpad on|off|toggle|status
                                 bottom screen becomes a touchpad only (no screen, no keyboard on it)

input (hosts with the input section)
  input kbd handshake            enable the keyboard's Fn layer
  input kbd backlight <0-3>      keyboard backlight`)
}

func status() error {
	dock := "n/a (no input section)"
	if cfg().InputOn() {
		dock = "detached"
		if docked() {
			dock = "docked"
		}
	}
	screen := "off"
	if edp2Active() {
		screen = "on"
	}
	top, err := brightnessPct()
	if err != nil {
		top = -1 // no internal panel (desktop)
	}
	bot, err := pctOf(botBL)
	if err != nil {
		bot = -1
	}
	override := screenOverride()
	if override == "" {
		override = "none (follows the keyboard)"
	}
	fmt.Printf("keyboard:   %s\nbottom:     %s\noverride:   %s\nbrightness: %d%% / %d%%\nsync:       %s\nautorotate: %s\nlog:        %s\n",
		dock, screen, override, top, bot,
		map[bool]string{true: "on", false: "off"}[brightnessSync()],
		map[bool]string{true: "on", false: "off"}[autoRotate()],
		logPath())
	return nil
}
