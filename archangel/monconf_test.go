package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The gate for moving the monitor rules from Lua to Go: on every fake machine
// below, `archangel mon conf` must print what monitors-legacy.lua prints. The Lua is
// the measured, working reference (it ran every host for months), so a
// difference is a bug in the port. Skipped without a `lua` binary.

const legacyLua = "../.config/hypr/monitors-legacy.lua"

// fakeMachine builds the kernel and state files monRules reads.
type fakeMachine struct {
	t   *testing.T
	env monEnv
}

func newMachine(t *testing.T, host string) *fakeMachine {
	d := t.TempDir()
	// the repo's own yaml, picked by hostname: yaml + Go must equal the legacy Lua
	c, err := loadConfig(realCfgDir(), host)
	if err != nil {
		t.Fatal(err)
	}
	m := &fakeMachine{t: t, env: monEnv{root: d + "/root", state: d + "/state", run: d + "/run", host: host, cfg: c}}
	for _, p := range []string{m.env.root + "/sys/class/drm", m.env.state, m.env.run} {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func (m *fakeMachine) write(path, content string) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		m.t.Fatal(err)
	}
}

// connector adds a DRM connector. edid nil = no EDID file content.
func (m *fakeMachine) connector(conn, status string, edid []byte) {
	dir := m.env.root + "/sys/class/drm/card1-" + conn
	m.write(dir+"/status", status+"\n")
	m.write(dir+"/edid", string(edid))
}

func (m *fakeMachine) usb(n int, vendor, product string) {
	dir := m.env.root + "/sys/bus/usb/devices/1-" + strconv.Itoa(n)
	m.write(dir+"/idVendor", vendor+"\n")
	m.write(dir+"/idProduct", product+"\n")
}

func (m *fakeMachine) lid(state string) {
	m.write(m.env.root+"/proc/acpi/button/lid/LID0/state", "state:      "+state+"\n")
}

// edid builds a 128-byte EDID: PNP maker letters, a model-name descriptor, and
// either a serial descriptor, the 32-bit serial field, or neither.
func edid(maker, name, serialText string, serialNum uint32) []byte {
	e := make([]byte, 128)
	m := (int(maker[0]-64) << 10) | (int(maker[1]-64) << 5) | int(maker[2]-64)
	e[8], e[9] = byte(m>>8), byte(m)
	e[10], e[11] = 0x34, 0x12 // product code, the name fallback
	e[12], e[13], e[14], e[15] = byte(serialNum), byte(serialNum>>8), byte(serialNum>>16), byte(serialNum>>24)
	desc := func(off int, tag byte, text string) {
		e[off+3] = tag
		copy(e[off+5:off+18], []byte(text+"\n            "))
	}
	if name != "" {
		desc(54, 0xFC, name)
	} else {
		e[54] = 1 // not a descriptor: a detailed timing
	}
	if serialText != "" {
		desc(72, 0xFF, serialText)
	} else {
		e[72] = 1
	}
	e[90], e[108] = 1, 1
	return e
}

var numField = regexp.MustCompile(`\b(scale|transform)=(\S+)`)

// normalise sorts the lines (the Lua lists connectors in `ls` order) and
// rewrites numbers to one spelling (Lua prints 1.50 as 1.5).
func normalise(out string) []string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		l = numField.ReplaceAllStringFunc(l, func(s string) string {
			kv := strings.SplitN(s, "=", 2)
			if f, err := strconv.ParseFloat(kv[1], 64); err == nil {
				return kv[0] + "=" + strconv.FormatFloat(f, 'g', -1, 64)
			}
			return s
		})
		lines = append(lines, l)
	}
	sort.Strings(lines)
	return lines
}

func goPlain(e monEnv) (string, string) {
	rules, outs, profile := monRules(e)
	var b strings.Builder
	for _, r := range rules {
		b.WriteString(r.plain() + "\n")
	}
	var mp strings.Builder
	mp.WriteString("profile " + profile + "\n")
	for _, o := range outs {
		mp.WriteString(o.conn + " " + o.id + "\n")
	}
	return b.String(), mp.String()
}

// luaPlain runs the legacy implementation against the same fake machine and
// returns its rules and the connector -> identity map it wrote.
func luaPlain(t *testing.T, e monEnv) (string, string) {
	t.Helper()
	cmd := exec.Command("lua", legacyLua)
	cmd.Env = append(os.Environ(), "MONITORS_ROOT="+e.root, "XDG_STATE_HOME="+e.state,
		"XDG_RUNTIME_DIR="+e.run, "HOSTNAME="+e.host)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("lua: %v", err)
	}
	mp, _ := os.ReadFile(e.run + "/hypr-monitors")
	return string(out), string(mp)
}

func TestMonConfMatchesLegacyLua(t *testing.T) {
	if _, err := exec.LookPath("lua"); err != nil {
		t.Skip("no lua")
	}
	acer := edid("ACR", "VG271U", "", 0x116146ca)
	msi := edid("CND", "MPG 322U X24", "", 0)
	plain := edid("GSM", "LG ULTRA", "", 0)
	withSerial := edid("DEL", "DELL P2225H", "8X1ABC3", 0)
	noName := edid("AUO", "", "", 0)
	duo := func(t *testing.T) *fakeMachine {
		m := newMachine(t, "binstar")
		m.connector("eDP-1", "connected", nil)
		m.connector("eDP-2", "connected", nil)
		m.connector("DP-1", "disconnected", nil)
		return m
	}
	cases := map[string]func(t *testing.T) *fakeMachine{
		"desktop, saved layout": func(t *testing.T) *fakeMachine {
			m := newMachine(t, "deathstar")
			m.connector("DP-1", "connected", acer)
			m.connector("DP-2", "connected", msi)
			m.connector("DP-3", "disconnected", nil)
			m.connector("HDMI-A-1", "disconnected", nil)
			m.write(m.env.state+"/hypr/layouts/ACR-VG271U-116146ca,CND-MPG322UX24",
				"CND-MPG322UX24,3840x2160@120,0x0,1.25,0\nACR-VG271U-116146ca,2560x1440@60,3072x360,1,0\n")
			return m
		},
		"desktop, nothing saved": func(t *testing.T) *fakeMachine {
			m := newMachine(t, "deathstar")
			m.connector("DP-1", "connected", acer)
			m.connector("HDMI-A-1", "connected", withSerial)
			return m
		},
		"saved line with 1.50 scale, a transform, and one monitor unsaved": func(t *testing.T) *fakeMachine {
			m := newMachine(t, "legion")
			m.connector("DP-1", "connected", acer)
			m.connector("DP-2", "connected", withSerial)
			m.write(m.env.state+"/hypr/layouts/ACR-VG271U-116146ca,DEL-DELLP2225H-8X1ABC3",
				"ACR-VG271U-116146ca,2560x1440@144,0x0,1.50,1\n")
			return m
		},
		"two identical monitors, told apart by port": func(t *testing.T) *fakeMachine {
			m := newMachine(t, "deathstar")
			m.connector("DP-1", "connected", plain)
			m.connector("DP-2", "connected", plain)
			m.write(m.env.state+"/hypr/layouts/GSM-LGULTRA@DP-1,GSM-LGULTRA@DP-2",
				"GSM-LGULTRA@DP-2,1920x1080@60,1920x0,1,0\n")
			return m
		},
		"no model name, short EDID, empty EDID": func(t *testing.T) *fakeMachine {
			m := newMachine(t, "deathstar")
			m.connector("DP-1", "connected", noName)
			m.connector("DP-2", "connected", acer[:64])
			m.connector("DP-3", "connected", nil)
			return m
		},
		"duo, keyboard lifted": duo,
		"duo, keyboard docked": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.usb(1, "0b05", "1bf2")
			m.usb(2, "046d", "c52b")
			return m
		},
		"duo, keyboard on bluetooth id only": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.usb(1, "0b05", "1bf3")
			return m
		},
		"duo, docked but override on": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.usb(1, "0b05", "1bf2")
			m.write(m.env.state+"/archangel/screen-override", "on\n")
			return m
		},
		"duo, lifted but override off": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.write(m.env.state+"/archangel/screen-override", "off\n")
			return m
		},
		"duo, rotated left-up": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.write(m.env.run+"/archangel/rotation", "left-up")
			return m
		},
		"duo, rotated bottom-up, mirror": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.write(m.env.run+"/archangel/rotation", "bottom-up")
			m.write(m.env.run+"/archangel/mode", "mirror")
			return m
		},
		"duo, mirror-flip, tent mode": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.write(m.env.run+"/archangel/mode", "mirror-flip")
			return m
		},
		"duo, unknown rotation and empty mode file": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.write(m.env.run+"/archangel/rotation", "sideways")
			m.write(m.env.run+"/archangel/mode", "")
			return m
		},
		"duo, powersave modes": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.write(m.env.run+"/ultrasave", "1\n")
			m.write(m.env.run+"/ultrasave-modes", "eDP-1 2880x1800@60\neDP-2 2880x1800@60\nDP-9 1x1@1\n")
			return m
		},
		"duo, powersave file present but off": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.write(m.env.run+"/ultrasave", "0\n")
			m.write(m.env.run+"/ultrasave-modes", "eDP-1 2880x1800@60\n")
			return m
		},
		"duo with external, saved, lid open": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.connector("DP-1", "connected", acer)
			m.lid("open")
			m.write(m.env.state+"/hypr/layouts/ACR-VG271U-116146ca,eDP-1,eDP-2",
				"eDP-1,2880x1800@120,0x0,1.5,0\neDP-2,2880x1800@120,0x1200,1.5,0\nACR-VG271U-116146ca,2560x1440@60,1920x0,1,0\n")
			return m
		},
		"clamshell: lid closed with an external": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.connector("DP-1", "connected", acer)
			m.lid("closed")
			return m
		},
		"lid closed, no external: panels untouched": func(t *testing.T) *fakeMachine {
			m := duo(t)
			m.lid("closed")
			return m
		},
		"plain laptop, one panel": func(t *testing.T) *fakeMachine {
			m := newMachine(t, "dellstar")
			m.connector("eDP-1", "connected", nil)
			return m
		},
		"legion: panel plus two displaylink screens, defaults by connector": func(t *testing.T) *fakeMachine {
			m := newMachine(t, "legion")
			m.connector("eDP-1", "connected", nil)
			m.connector("DVI-I-1", "connected", plain)
			m.connector("DVI-I-2", "connected", withSerial)
			m.connector("HDMI-A-1", "disconnected", nil)
			return m
		},
		"nothing connected": func(t *testing.T) *fakeMachine {
			m := newMachine(t, "deathstar")
			m.connector("DP-1", "disconnected", nil)
			return m
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			m := build(t)
			wantRules, wantMap := luaPlain(t, m.env)
			gotRules, gotMap := goPlain(m.env)
			if w, g := strings.Join(normalise(wantRules), "\n"), strings.Join(normalise(gotRules), "\n"); w != g {
				t.Errorf("rules differ\nlua:\n%s\ngo:\n%s", w, g)
			}
			if w, g := strings.Join(normalise(wantMap), "\n"), strings.Join(normalise(gotMap), "\n"); w != g {
				t.Errorf("identity map differs\nlua:\n%s\ngo:\n%s", w, g)
			}
		})
	}
}

// The machine this runs on, when it has screens: the real kernel files.
func TestMonConfMatchesLegacyLuaHere(t *testing.T) {
	if _, err := exec.LookPath("lua"); err != nil {
		t.Skip("no lua")
	}
	if m, _ := filepath.Glob("/sys/class/drm/card*-*"); len(m) == 0 {
		t.Skip("no drm connectors")
	}
	e := realMonEnv()
	c, err := loadConfig(realCfgDir(), e.host)
	if err != nil {
		t.Fatal(err)
	}
	e.cfg = c
	e.root = ""
	// the Lua writes the identity map into the runtime dir; keep that out of the live one
	e.run = t.TempDir()
	for _, f := range []string{"ultrasave", "ultrasave-modes"} {
		if b, err := os.ReadFile(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), f)); err == nil {
			os.WriteFile(filepath.Join(e.run, f), b, 0644)
		}
	}
	wantRules, wantMap := luaPlain(t, e)
	gotRules, gotMap := goPlain(e)
	if w, g := strings.Join(normalise(wantRules), "\n"), strings.Join(normalise(gotRules), "\n"); w != g {
		t.Errorf("rules differ on this machine\nlua:\n%s\ngo:\n%s", w, g)
	}
	if w, g := strings.Join(normalise(wantMap), "\n"), strings.Join(normalise(gotMap), "\n"); w != g {
		t.Errorf("identity map differs on this machine\nlua:\n%s\ngo:\n%s", w, g)
	}
}

func TestHyprOutputRefusesUnsafeText(t *testing.T) {
	ok := monRule{output: "DP-1", mode: "2560x1440@59.95", pos: "-1920x0", scale: "1.25", transform: "0"}
	if s, err := ok.hypr(); err != nil || !strings.Contains(s, `mode = "2560x1440@59.95"`) {
		t.Fatalf("good rule: %q, %v", s, err)
	}
	for _, bad := range []monRule{
		{output: `DP-1" }) os.exit() --`, mode: "preferred", pos: "auto", scale: "1", transform: "0"},
		{output: "DP-1", mode: "preferred", pos: "auto", scale: "1 }) os.exit()", transform: "0"},
		{output: "DP-1", mode: "preferred", pos: "auto", scale: "1", transform: "x"},
	} {
		if s, err := bad.hypr(); err == nil {
			t.Errorf("accepted a rule that must be refused: %s", s)
		}
	}
}

// The shim in .config/hypr/monitors.lua: it must apply archangel rules when archangel
// answers properly, and run the legacy file in every other case. A hung archangel is
// the one that matters most: the shim runs on Hyprland's main thread.
func TestShimFallsBackToLegacy(t *testing.T) {
	for _, bin := range []string{"lua", "timeout"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip("no " + bin)
		}
	}
	shim, err := filepath.Abs("../.config/hypr/monitors.lua")
	if err != nil {
		t.Fatal(err)
	}
	const good = `hl.monitor({ output = "DP-1", mode = "preferred", position = "auto", scale = 1, transform = 0, mirror = "none", disabled = false })`
	cases := []struct {
		name, bin, want string // bin: the fake binary's script, "" = not installed
	}{
		{"archangel answers", "#!/bin/sh\necho '" + good + "'\necho '" + hyprOK + "'\n", "DP-1"},
		{"archangel not installed", "", "LEGACY"},
		{"archangel fails with no output", "#!/bin/sh\nexit 1\n", "LEGACY"},
		{"archangel cut short, no ok line", "#!/bin/sh\necho '" + good + "'\n", "LEGACY"},
		{"archangel prints broken lua", "#!/bin/sh\necho 'hl.monitor({ output = '\necho '" + hyprOK + "'\n", "LEGACY"},
		{"archangel hangs", "#!/bin/sh\nsleep 20\n", "LEGACY"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			m := &fakeMachine{t: t}
			m.write(home+"/.config/hypr/monitors-legacy.lua", `hl.monitor({ output = "LEGACY" })`)
			if c.bin != "" {
				m.write(home+"/go/bin/archangel", c.bin)
				os.Chmod(home+"/go/bin/archangel", 0755)
			}
			m.write(home+"/harness.lua", `
				local calls = {}
				hl = { monitor = function(r) calls[#calls + 1] = r.output end }
				dofile(arg[1])
				print(table.concat(calls, ","))`)
			cmd := exec.Command("lua", home+"/harness.lua", shim)
			cmd.Env = append(os.Environ(), "HOME="+home)
			out, err := cmd.CombinedOutput()
			if got := strings.TrimSpace(string(out)); err != nil || got != c.want {
				t.Fatalf("applied %q (err %v), want %q", got, err, c.want)
			}
		})
	}
}

// findPanels must pick the Duo's two real panels in the old fixed order, skip
// the screenpad node that is not a DRM backlight, and still name the Duo's
// paths when a machine has no backlight at all.
func TestFindPanels(t *testing.T) {
	d := t.TempDir()
	bl := d + "/class/backlight"
	node := func(target, name string) {
		os.MkdirAll(d+"/"+target, 0755)
		os.MkdirAll(bl, 0755)
		if err := os.Symlink(d+"/"+target, bl+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	if top, bot := findPanels(bl); top != bl+"/intel_backlight" || bot != bl+"/card1-eDP-2-backlight" {
		t.Fatalf("no backlights: got %s, %s", top, bot)
	}
	node("devices/platform/asus-nb-wmi/backlight/asus_screenpad", "asus_screenpad")
	node("devices/pci0/drm/card1/card1-eDP-2/card1-eDP-2-backlight", "card1-eDP-2-backlight")
	node("devices/pci0/drm/card1/card1-eDP-1/intel_backlight", "intel_backlight")
	if top, bot := findPanels(bl); top != bl+"/intel_backlight" || bot != bl+"/card1-eDP-2-backlight" {
		t.Fatalf("duo: got %s, %s", top, bot)
	}
	// a laptop whose only node is not under drm still gets its slider
	d2 := t.TempDir()
	os.MkdirAll(d2+"/real/nvidia_0", 0755)
	os.MkdirAll(d2+"/bl", 0755)
	os.Symlink(d2+"/real/nvidia_0", d2+"/bl/nvidia_0")
	if top, _ := findPanels(d2 + "/bl"); top != d2+"/bl/nvidia_0" {
		t.Fatalf("lone non-drm node: got %s", top)
	}
}
