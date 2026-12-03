package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Persisted session preferences (autorotate, brightness sync). Deliberately
// NOT $XDG_RUNTIME_DIR: that is wiped on every boot, which silently reset
// autorotate to off each time — a user preference has to outlive the session.
func statePath(name string) string {
	dir := stateRoot()
	if dir == "" {
		return filepath.Join(os.TempDir(), "archangel-"+name)
	}
	dir = filepath.Join(dir, "archangel")
	os.MkdirAll(dir, 0755) // best-effort; the write below reports the real error
	return filepath.Join(dir, name)
}

// stateRoot is $XDG_STATE_HOME, or ~/.local/state; "" if there is no home.
func stateRoot() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state")
}

// migrateState moves the persistent state dir from the program's old name
// (duo) to archangel. Run once by `watch` before anything reads state. Only
// persistent state needs it: the runtime dir and the Hyprland session files
// do not survive a reboot or a session, so they just start fresh under the new
// names. If both dirs exist something unexpected happened: leave both alone.
func migrateState(root string) {
	if root == "" {
		return
	}
	oldDir, newDir := filepath.Join(root, "duo"), filepath.Join(root, "archangel")
	if _, err := os.Stat(oldDir); err != nil {
		return
	}
	if _, err := os.Stat(newDir); err == nil {
		logf("state: both %s and %s exist, leaving both alone", oldDir, newDir)
		return
	}
	if err := os.Rename(oldDir, newDir); err != nil {
		logf("state: migrating %s to %s failed: %v", oldDir, newDir, err)
		return
	}
	logf("state: migrated %s to %s", oldDir, newDir)
}

func stateRead(name string) string {
	b, err := os.ReadFile(statePath(name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func stateWrite(name, val string) error {
	return os.WriteFile(statePath(name), []byte(val), 0644)
}

// Manual override of the bottom screen: "on", "off", or "" for none. Read by
// ~/.config/hypr/monitors.lua; without it the panel follows the keyboard. It is
// cleared whenever the keyboard docks
// or undocks — physically moving the thing is a fresh statement of intent, and
// a latch you cannot remember setting is worse than no latch.
func screenOverride() string {
	switch v := stateRead("screen-override"); v {
	case "on", "off":
		return v
	}
	return ""
}

func setScreenOverride(v string) {
	if v == "" {
		os.Remove(statePath("screen-override"))
		return
	}
	stateWrite("screen-override", v)
}

// Display state that should NOT survive a reboot (mirror mode, rotation): a
// fresh boot comes back stacked and upright. monitors.lua reads the same paths.
func runtimePath(name string) string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "archangel")
	os.MkdirAll(dir, 0700) // best-effort; the write reports the real error
	return filepath.Join(dir, name)
}

func runtimeWrite(name, val string) error {
	return os.WriteFile(runtimePath(name), []byte(val), 0644)
}
