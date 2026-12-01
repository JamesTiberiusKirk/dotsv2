// duo — Zenbook Duo (UX8406CA / binstar) session utility for Hyprland.
// Session-scoped: started by hypr hosts/binstar.lua, talks to the compositor
// via `hyprctl eval` (the lua parser rejects `hyprctl keyword`). No root: the
// backlight writes need the video group (install.sh adds it).
//
//	duo watch                        dock/undock daemon (eDP-2 off when keyboard docks)
//	duo screen on|off|toggle|status  manual bottom-screen control
//	duo brightness up|down|get|set N [top|bottom|<connector>] | sync on|off | ext
//	duo mon conf [--hypr] | apply | save | scale <output> <scale>
//	duo layout stacked|mirror|mirror-flip|top-only
//	duo status
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "watch":
		err = watch()
	case "screen":
		err = screenLatched(arg(2))
	case "brightness":
		err = brightnessCmd(arg(2), arg(3), arg(4))
	case "mon":
		err = monCmd(os.Args[2:])
	case "layout":
		err = layoutCmd(arg(2))
	case "kbd":
		err = kbdCmd(arg(2), arg(3))
	case "orientation":
		err = orientationCmd()
	case "rotate":
		err = rotateCmd(arg(2))
	case "autorotate":
		err = autoRotateCmd(arg(2))
	case "status":
		err = status()
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "duo:", err)
		os.Exit(1)
	}
	// anything that may have changed state: let the daemon republish now
	switch os.Args[1] {
	case "screen", "brightness", "layout", "kbd", "rotate", "autorotate":
		notifyDaemon()
	}
}

func arg(i int) string {
	if len(os.Args) > i {
		return os.Args[i]
	}
	return ""
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: duo <command>
  watch                          run the dock/undock daemon
  screen on|off|toggle|status    bottom screen (eDP-2); on/off/toggle latch an
                                 override, cleared next time the keyboard moves
  screen auto                    drop the override, follow the keyboard again
  brightness up|down|set N [top|bottom|<connector>]
                                 no target: locked moves every monitor, unlocked
                                 moves the focused one; <connector> is DP-1 etc.
  brightness get                 "<top> <bottom>" percent, bottom -1 if absent
  brightness ext                 "<connector> <pct>" per external DDC monitor
  brightness refresh             daemon re-detects externals and re-reads them
  brightness sync on|off|status  lock every monitor together (keys included)
  layout stacked|mirror|mirror-flip|top-only
  mon conf [--hypr]              the monitor rules for what is plugged in now (pure; --hypr prints Lua)
  mon apply                      re-run monitors.lua inside Hyprland (the daemon does this on hotplug)
  mon apply --settle             first wait until the connected set holds still, then check for a stuck monitor
  mon save                       record what is on screen as this monitor set's saved layout
  mon scale <output> <scale>     change one output's scale, shift what is attached to it, apply
  kbd handshake|backlight N      enable the Fn layer / set keyboard backlight (0-3)
  orientation                    accelerometer + hinge angles + detected orientation
  rotate auto|normal|left-up|right-up|bottom-up
  autorotate on|off|status       follow the accelerometer (off by default)
  status`)
	os.Exit(2)
}

func status() error {
	dock := "detached"
	if docked() {
		dock = "docked"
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
