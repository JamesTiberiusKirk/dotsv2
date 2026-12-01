package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dpmsRig is a fake machine, a fake hyprctl that logs every call, and the env
// pointing at them. No HYPRLAND_INSTANCE_SIGNATURE: no daemon can be reached.
type dpmsRig struct {
	m   *fakeMachine
	log string // every hyprctl call, one per line
	bin string
	e   monEnv
}

func newDpmsRig(t *testing.T) *dpmsRig {
	m := newMachine(t, "deathstar")
	m.connector("DP-1", "connected", edid("ACR", "VG271U", "", 0x116146ca))
	bin := t.TempDir()
	log := bin + "/calls"
	m.write(bin+"/hyprctl", "#!/bin/sh\necho \"$1 $2\" >> "+log+"\ncase \"$1\" in\nmonitors) cat "+bin+"/monitors.json ;;\neval) echo ok ;;\nesac\n")
	os.Chmod(bin+"/hyprctl", 0755)
	m.write(bin+"/monitors.json", `[{"name":"DP-1","width":2560,"height":1440,"refreshRate":59.95,"x":0,"y":0,"scale":1.00,"transform":0}]`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("MONITORS_ROOT", m.env.root)
	t.Setenv("XDG_STATE_HOME", m.env.state)
	t.Setenv("XDG_RUNTIME_DIR", m.env.run)
	t.Setenv("HOSTNAME", "deathstar")
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	return &dpmsRig{m: m, log: log, bin: bin, e: realMonEnv()}
}

func (r *dpmsRig) calls() string {
	b, _ := os.ReadFile(r.log)
	return string(b)
}

const (
	dispOff = `dispatch hl.dsp.dpms({ action = "off" })`
	dispOn  = `dispatch hl.dsp.dpms({ action = "on" })`
)

func TestDpmsOffThenStatus(t *testing.T) {
	r := newDpmsRig(t)
	if screensOff() {
		t.Fatal("no record yet")
	}
	if err := dpmsCmd("off"); err != nil {
		t.Fatal(err)
	}
	if !screensOff() {
		t.Error("off must leave the record")
	}
	if got := strings.TrimSpace(r.calls()); got != dispOff {
		t.Errorf("hyprctl calls: %q", got)
	}
}

func TestDpmsOnClearsAndReapplies(t *testing.T) {
	r := newDpmsRig(t)
	r.m.write(runtimePath(dpmsRecord), "off\n")
	if err := dpmsCmd("on"); err != nil {
		t.Fatal(err)
	}
	if screensOff() {
		t.Error("on must clear the record")
	}
	c := r.calls()
	if !strings.HasPrefix(c, dispOn+"\n") {
		t.Errorf("dpms on must be dispatched first: %q", c)
	}
	if !strings.Contains(c, "eval dofile(") || !strings.Contains(c, "monitors.lua") {
		t.Errorf("on must re-run the shim: %q", c)
	}
}

func TestDpmsFailedOffLeavesNoRecord(t *testing.T) {
	r := newDpmsRig(t)
	r.m.write(r.bin+"/hyprctl", "#!/bin/sh\nexit 1\n")
	if err := dpmsCmd("off"); err == nil {
		t.Error("a failed dispatch must be an error")
	}
	if screensOff() {
		t.Error("the record must not claim off when nothing was turned off")
	}
}

func TestDpmsBadAction(t *testing.T) {
	newDpmsRig(t)
	if err := dpmsCmd("sideways"); err == nil {
		t.Error("want an error")
	}
}

// The daemon path: a listener on the daemon's socket path serving handle, the
// way extServe does. The request is answered only after the work is done.
func TestDpmsThroughDaemon(t *testing.T) {
	r := newDpmsRig(t)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "s")
	if err := os.MkdirAll(filepath.Join(r.m.env.run, "hypr", "s"), 0755); err != nil {
		t.Fatal(err)
	}
	if daemon, _ := extAsk("dpms off"); daemon {
		t.Fatal("nobody is listening yet")
	}
	path, err := extSocketPath()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Skipf("no unix socket here: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go (&extServer{}).handle(c)
		}
	}()
	if err := dpmsCmd("off"); err != nil {
		t.Fatal(err)
	}
	// no sleep: the client only returned after the daemon side finished
	if !screensOff() {
		t.Error("the daemon must have recorded off before the client returned")
	}
	if got := strings.TrimSpace(r.calls()); got != dispOff {
		t.Errorf("hyprctl calls: %q", got)
	}
}

func TestHotplugIgnoredByRecordFirst(t *testing.T) {
	r := newDpmsRig(t)
	r.m.write(runtimePath(dpmsRecord), "off\n")
	if !hotplugIgnored() {
		t.Error("record says off: ignore")
	}
	if got := r.calls(); got != "" {
		t.Errorf("the record must be enough, hyprctl was asked: %q", got)
	}
}

func TestHotplugFallsBackToHyprctl(t *testing.T) {
	r := newDpmsRig(t)
	if hotplugIgnored() {
		t.Error("everything is on")
	}
	if !strings.Contains(r.calls(), "monitors") {
		t.Errorf("no record: hyprctl must be asked, got %q", r.calls())
	}
	r.m.write(r.bin+"/monitors.json", `[{"name":"DP-1","width":2560,"height":1440,"dpmsStatus":false}]`)
	if !hotplugIgnored() {
		t.Error("hyprctl says an output is dark: ignore")
	}
}

// A cheap guard against the generated hypridle config drifting back to raw
// dispatches. The script is never run here (it restarts hypridle).
func TestIdleScriptUsesArchangelDpms(t *testing.T) {
	b, err := os.ReadFile("../.config/hypr/scripts/idle")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "hl.dsp.dpms") {
		t.Error("idle must not dispatch dpms itself")
	}
	for _, want := range []string{"archangel mon dpms off", "archangel mon dpms on", "loginctl lock-session; ~/go/bin/archangel mon dpms off"} {
		if !strings.Contains(s, want) {
			t.Errorf("idle lost %q", want)
		}
	}
}
