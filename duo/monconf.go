package main

// `duo mon conf`: what every connected screen should be doing right now, as
// Hyprland monitor rules. A port of the logic that lived in
// .config/hypr/monitors.lua (kept as monitors-legacy.lua until the cutover);
// monitors.lua is now a shim that runs this and loads the output.
//
// PURE on purpose. It reads kernel files and state files and prints. It never
// talks to the daemon and never calls hyprctl: Hyprland is busy running the
// shim while this runs, so either would wait on Hyprland waiting on us.
// The one write is the connector -> identity map, which `duo mon save|scale` and
// the LCARS shell read; it does not take the layouts lock.
//
// Inputs, one owner each:
//   kernel     which connectors are connected, each monitor's EDID, the lid
//   layout     $XDG_STATE_HOME/hypr/layouts/<profile>   duo mon save|scale
//   duo        $XDG_STATE_HOME/duo/screen-override, $XDG_RUNTIME_DIR/duo/{mode,rotation}
//   powersave  $XDG_RUNTIME_DIR/ultrasave{,-modes}

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// monEnv is every place monRules reads from, so tests can point it at a fake
// machine. root prefixes the kernel paths (/sys, /proc); empty on a real run.
type monEnv struct {
	root  string // "" = the real machine
	state string // $XDG_STATE_HOME
	run   string // $XDG_RUNTIME_DIR
	host  string
}

func realMonEnv() monEnv {
	home := os.Getenv("HOME")
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(home, ".local/state")
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		run = "/tmp"
	}
	host := os.Getenv("HOSTNAME")
	if host == "" {
		host = read("/etc/hostname")
	}
	if host == "" {
		host = "unknown"
	}
	return monEnv{root: os.Getenv("MONITORS_ROOT"), state: state, run: run, host: host}
}

// monRule is one screen's rule. scale and transform stay as the text they were
// written with ("1.25", "1"), so nothing is lost or reformatted on the way
// through; they are validated as numbers before being printed as Lua.
type monRule struct {
	output    string
	disabled  bool
	mirror    string // "" = not mirroring
	mode, pos string
	scale     string
	transform string
}

type monOutput struct{ conn, id string }

// Layout used when a monitor has no saved line, keyed by host then connector.
// Built-in panels are keyed by connector (see monIdentity), so these match.
var monDefaults = map[string]map[string]monRule{
	"binstar": {
		// logical px: 1800 / 1.5 = 1200
		"eDP-1": {mode: "2880x1800@120", pos: "0x0", scale: "1.5"},
		"eDP-2": {mode: "2880x1800@120", pos: "0x1200", scale: "1.5"},
	},
	// pinned at scale 1 so a reload does not fall back to DPI auto-scale (1.5)
	"dellstar": {
		"eDP-1": {mode: "preferred", pos: "0x0", scale: "1"},
	},
	// the panel left of two DisplayLink screens
	"legion": {
		"eDP-1":   {mode: "preferred", pos: "-1920x0", scale: "1"},
		"DVI-I-1": {mode: "preferred", pos: "0x0", scale: "1"},
		"DVI-I-2": {mode: "preferred", pos: "2560x0", scale: "1"},
	},
}
var monFallback = monRule{mode: "preferred", pos: "auto", scale: "1"}

// Zenbook Duo: rotation is not a per-panel transform. Turning the machine turns
// the stack, so stacked-on-top becomes side by side. Positions are logical px
// at scale 1.5. Sides as observed on the machine: with the left edge up, the
// panel that was on top lands on the RIGHT.
var monRotation = map[string]struct{ tf, top, bottom string }{
	"normal":    {tf: "0"},
	"bottom-up": {tf: "2", top: "0x1200", bottom: "0x0"},
	"left-up":   {tf: "1", top: "1200x0", bottom: "0x0"},
	"right-up":  {tf: "3", top: "0x0", bottom: "1200x0"},
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// monIdentity is a monitor's identity from its EDID: maker, model, serial.
// Layouts follow the monitor, not the port. Built-in panels keep their
// connector name: they never move, and on the Duo both report the same EDID.
//
// These strings are the saved-layout filenames. They must stay byte for byte
// what the Lua produced, or every saved layout silently stops matching.
func monIdentity(conn, dir string) string {
	if strings.HasPrefix(conn, "eDP") {
		return conn
	}
	e, err := os.ReadFile(filepath.Join(dir, "edid"))
	if err != nil || len(e) < 128 {
		return conn
	}
	// bytes 8-9: three 5-bit letters, the PNP maker code (ACR = Acer)
	m := int(e[8])<<8 | int(e[9])
	maker := string([]byte{byte(64 + (m/1024)%32), byte(64 + (m/32)%32), byte(64 + m%32)})
	// descriptors at 54/72/90/108: tag 0xFC is the model name, 0xFF the serial
	name, serial := "", ""
	for _, off := range []int{54, 72, 90, 108} {
		if e[off] != 0 || e[off+1] != 0 {
			continue
		}
		txt := string(e[off+5 : off+18])
		if i := strings.IndexByte(txt, '\n'); i >= 0 {
			txt = txt[:i]
		}
		txt = nonAlnum.ReplaceAllString(txt, "")
		switch e[off+3] {
		case 0xFC:
			name = txt
		case 0xFF:
			serial = txt
		}
	}
	if name == "" {
		name = fmt.Sprintf("%02x%02x", e[11], e[10])
	}
	if serial == "" {
		if n := uint32(e[12]) | uint32(e[13])<<8 | uint32(e[14])<<16 | uint32(e[15])<<24; n != 0 {
			serial = fmt.Sprintf("%x", n)
		}
	}
	if serial != "" {
		return maker + "-" + name + "-" + serial
	}
	return maker + "-" + name
}

var cardConn = regexp.MustCompile(`card\d+-(.+)$`)

// monOutputs is every connected output, from the kernel rather than the
// compositor: an output Hyprland has disabled is still plugged in and must keep
// its place in the profile key.
// ponytail: globs every card; a multi-GPU host (legion) would pull in connectors
// nobody scans out to. Filter by card when that host migrates.
func monOutputs(e monEnv) []monOutput {
	dirs, _ := filepath.Glob(e.root + "/sys/class/drm/card*-*")
	sort.Strings(dirs)
	var outs []monOutput
	seen := map[string]int{}
	for _, d := range dirs {
		if read(d+"/status") != "connected" {
			continue
		}
		m := cardConn.FindStringSubmatch(d)
		if m == nil {
			continue
		}
		id := monIdentity(m[1], d)
		outs = append(outs, monOutput{conn: m[1], id: id})
		seen[id]++
	}
	// two identical monitors without serials: tell them apart by port
	for i := range outs {
		if seen[outs[i].id] > 1 {
			outs[i].id += "@" + outs[i].conn
		}
	}
	return outs
}

func monProfile(outs []monOutput) string {
	ids := make([]string, len(outs))
	for i, o := range outs {
		ids[i] = o.id
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// usbPresent reports whether a USB device with this vendor:product is plugged in.
func usbPresent(root, vendor, product string) bool {
	vendors, _ := filepath.Glob(root + "/sys/bus/usb/devices/*/idVendor")
	for _, v := range vendors {
		if read(v) == vendor && read(filepath.Dir(v)+"/idProduct") == product {
			return true
		}
	}
	return false
}

func readOr(path, def string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	return strings.TrimSpace(string(b))
}

// monRules resolves the rules. Returned in connector order, with the outputs
// and profile they were computed for.
func monRules(e monEnv) ([]monRule, []monOutput, string) {
	outs := monOutputs(e)
	profile := monProfile(outs)

	// saved layout for this exact set of monitors: id,mode,pos,scale,transform
	saved := map[string]monRule{}
	b, _ := os.ReadFile(filepath.Join(e.state, "hypr/layouts", profile))
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ",")
		if len(f) < 4 || f[0] == "" || f[1] == "" || f[2] == "" || f[3] == "" {
			continue
		}
		r := monRule{mode: f[1], pos: f[2], scale: f[3], transform: "0"}
		if len(f) > 4 && isNumber(f[4]) {
			r.transform = f[4]
		}
		saved[f[0]] = r
	}

	rules := map[string]*monRule{}
	for _, o := range outs {
		r, ok := saved[o.id]
		if !ok {
			if r, ok = monDefaults[e.host][o.conn]; !ok {
				r = monFallback
			}
		}
		if r.transform == "" {
			r.transform = "0"
		}
		r.output = o.conn
		rules[o.conn] = &r
	}

	// Zenbook Duo: duo decides the two panels' power, mirroring and rotation.
	bottomOff := false
	if top, bottom := rules["eDP-1"], rules["eDP-2"]; top != nil && bottom != nil {
		// a manual `duo screen on|off` (or a layout preset) latches an override;
		// without one the panel follows the keyboard
		want := readOr(filepath.Join(e.state, "duo/screen-override"), "")
		if want != "on" && want != "off" {
			// the pogo-pin keyboard is USB 0b05:1bf2 while it covers eDP-2
			want = map[bool]string{true: "off", false: "on"}[usbPresent(e.root, kbVendor, kbProduct)]
		}
		bottomOff = want == "off"

		mode := readOr(filepath.Join(e.run, "duo/mode"), "stacked")
		rot, ok := monRotation[readOr(filepath.Join(e.run, "duo/rotation"), "normal")]
		if !ok {
			rot = monRotation["normal"]
		}
		if rot.tf != "0" {
			top.transform, bottom.transform = rot.tf, rot.tf
			top.pos, bottom.pos = rot.top, rot.bottom
		} else {
			top.transform, bottom.transform = "0", "0"
		}
		if mode == "mirror-flip" {
			top.transform = "2" // tent mode: the top panel faces whoever sits across
		}
		if mode == "mirror" || mode == "mirror-flip" {
			bottom.mirror = "eDP-1"
		}
	}

	// powersave drops each screen to its lowest refresh; the modes are computed
	// by .scripts/powersave (it can ask hyprctl, this cannot)
	if readOr(filepath.Join(e.run, "ultrasave"), "") == "1" {
		for _, line := range strings.Split(readOr(filepath.Join(e.run, "ultrasave-modes"), ""), "\n") {
			if f := strings.Fields(line); len(f) >= 2 && rules[f[0]] != nil {
				rules[f[0]].mode = f[1]
			}
		}
	}

	// Clamshell: lid shut with an external plugged in -> the built-in panels go
	// dark and Hyprland moves their workspaces onto the externals. Lid shut with
	// no external: panels untouched, elogind suspends.
	clamshell := false
	lids, _ := filepath.Glob(e.root + "/proc/acpi/button/lid/*/state")
	for _, l := range lids {
		if strings.Contains(read(l), "closed") {
			for _, o := range outs {
				if !strings.HasPrefix(o.conn, "eDP") {
					clamshell = true
				}
			}
		}
	}

	out := make([]monRule, 0, len(outs))
	for _, o := range outs {
		r := *rules[o.conn]
		if (o.conn == "eDP-2" && bottomOff) || (clamshell && strings.HasPrefix(o.conn, "eDP")) {
			r = monRule{output: o.conn, disabled: true}
		}
		out = append(out, r)
	}
	return out, outs, profile
}

func isNumber(s string) bool {
	_, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return err == nil
}

// plain is the human and script form: one screen per line, key=value, keys
// sorted. Same shape the Lua dry run printed.
func (r monRule) plain() string {
	switch {
	case r.disabled:
		return "disabled=true output=" + r.output
	case r.mirror != "":
		return fmt.Sprintf("disabled=false mirror=%s output=%s transform=0", r.mirror, r.output)
	}
	return fmt.Sprintf("disabled=false mirror=none mode=%s output=%s position=%s scale=%s transform=%s",
		r.mode, r.output, r.pos, r.scale, r.transform)
}

// Only these characters may reach Lua source. Everything a rule holds is a
// connector, a mode or a position; anything else means a corrupt state file,
// and the rule is refused rather than quoted.
var luaSafe = regexp.MustCompile(`^[A-Za-z0-9@x._-]+$`)

// hypr is the rule as Hyprland Lua. mirror = "none" and disabled = false are
// not redundant: a rule that omits either leaves a previous mirror or a
// disabled output in place.
func (r monRule) hypr() (string, error) {
	for _, s := range []string{r.output, r.mirror, r.mode, r.pos} {
		if s != "" && !luaSafe.MatchString(s) {
			return "", fmt.Errorf("refusing %q in a rule for %s", s, r.output)
		}
	}
	switch {
	case r.disabled:
		return fmt.Sprintf(`hl.monitor({ output = %q, disabled = true })`, r.output), nil
	case r.mirror != "":
		return fmt.Sprintf(`hl.monitor({ output = %q, transform = 0, mirror = %q, disabled = false })`, r.output, r.mirror), nil
	}
	if !isNumber(r.scale) || !isNumber(r.transform) {
		return "", fmt.Errorf("scale %q / transform %q for %s are not numbers", r.scale, r.transform, r.output)
	}
	return fmt.Sprintf(`hl.monitor({ output = %q, mode = %q, position = %q, scale = %s, transform = %s, mirror = "none", disabled = false })`,
		r.output, r.mode, r.pos, strings.TrimSpace(r.scale), strings.TrimSpace(r.transform)), nil
}

// hyprOK is the last line of `mon conf --hypr`. The shim only loads output
// that ends with it, so a run killed halfway (timeout) is never half applied.
const hyprOK = "-- duo mon conf: ok"

// writeMonMap records connector -> identity for duo mon save|scale
// and the LCARS shell, so there is one EDID parser, not two.
func writeMonMap(e monEnv, outs []monOutput, profile string) {
	var b strings.Builder
	fmt.Fprintf(&b, "profile %s\n", profile)
	for _, o := range outs {
		fmt.Fprintf(&b, "%s %s\n", o.conn, o.id)
	}
	os.WriteFile(filepath.Join(e.run, "hypr-monitors"), []byte(b.String()), 0644)
}

func monCmd(args []string) error {
	a := func(i int) string {
		if len(args) > i {
			return args[i]
		}
		return ""
	}
	switch a(0) {
	case "apply":
		// no daemon needed: startup runs this before the daemon may be up.
		// --settle is the old no-argument script: wait out a moving connected
		// set, apply, check for a stuck monitor.
		if a(1) == "--settle" {
			monSettleApply(realMonEnv(), "duo mon apply --settle")
			return nil
		}
		return monApply(realMonEnv())
	case "save":
		return monSave(realMonEnv())
	case "scale":
		if a(1) == "" || a(2) == "" {
			return fmt.Errorf("mon scale: want <output> <scale>")
		}
		return monScale(realMonEnv(), a(1), a(2))
	case "conf":
		return monConf(a(1))
	}
	return fmt.Errorf("mon: want conf [--hypr]|apply [--settle]|save|scale <output> <scale>, got %q", a(0))
}

func monConf(flag string) error {
	e := realMonEnv()
	rules, outs, profile := monRules(e)
	writeMonMap(e, outs, profile)
	if flag != "--hypr" {
		for _, r := range rules {
			fmt.Println(r.plain())
		}
		return nil
	}
	var b strings.Builder
	for _, r := range rules {
		line, err := r.hypr()
		if err != nil {
			return err // nothing printed: the shim falls back
		}
		b.WriteString(line + "\n")
	}
	fmt.Print(b.String() + hyprOK + "\n")
	return nil
}
