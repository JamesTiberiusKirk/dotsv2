package main

// `archangel mon conf`: what every connected screen should be doing right now, as
// Hyprland monitor rules. A port of the logic that lived in
// .config/hypr/monitors.lua (kept as monitors-legacy.lua until the cutover);
// monitors.lua is now a shim that runs this and loads the output.
//
// PURE on purpose. It reads kernel files and state files and prints. It never
// talks to the daemon and never calls hyprctl: Hyprland is busy running the
// shim while this runs, so either would wait on Hyprland waiting on us.
// The one write is the connector -> identity map, which `archangel mon save|scale` and
// the LCARS shell read; it does not take the layouts lock.
//
// Inputs, one owner each:
//   kernel     which connectors are connected, each monitor's EDID, the lid
//   layout     $XDG_STATE_HOME/hypr/layouts/<profile>   archangel mon save|scale
//   archangel        $XDG_STATE_HOME/archangel/screen-override, $XDG_RUNTIME_DIR/archangel/{mode,rotation}
//   touchpad   $XDG_RUNTIME_DIR/archangel/touchpad   bottom panel is a touchpad (touchpad.go)
//   powersave  $XDG_RUNTIME_DIR/ultrasave{,-modes}

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// monEnv is every place monRules reads from, so tests can point it at a fake
// machine. root prefixes the kernel paths (/sys, /proc); empty on a real run.
type monEnv struct {
	root  string // "" = the real machine
	state string // $XDG_STATE_HOME
	run   string // $XDG_RUNTIME_DIR
	host  string
	cfg   *Config // nil = the process-wide one (cfg()), which the daemon reloads
}

// conf is the config this env reads rules from.
func (e monEnv) conf() *Config {
	if e.cfg != nil {
		return e.cfg
	}
	return cfg()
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

// Layout used when a monitor has no saved line comes from the host's config
// (mon.defaults, keyed by connector). Built-in panels are keyed by connector
// (see monIdentity), so these match. Anything not listed gets monFallback.
var monFallback = monRule{mode: "preferred", pos: "auto", scale: "1"}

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
			if d, found := e.conf().Mon.Defaults[o.conn]; found {
				// a field the config leaves out takes the fallback's value
				r = monFallback
				if d.Mode != "" {
					r.mode = d.Mode
				}
				if d.Position != "" {
					r.pos = d.Position
				}
				if d.Scale != "" {
					r.scale = d.Scale
				}
			} else {
				r = monFallback
			}
		}
		if r.transform == "" {
			r.transform = "0"
		}
		r.output = o.conn
		rules[o.conn] = &r
	}

	// Zenbook Duo: archangel decides the two panels' power, mirroring and
	// rotation. Only on a host whose config names the two panels (mon.panels).
	bottomOff, bottomConn, touchpad := false, "", false
	if p := e.conf().Mon.Panels; len(p) == 2 {
		if top, bottom := rules[p[0]], rules[p[1]]; top != nil && bottom != nil {
			bottomConn = p[1]
			// touchpad mode: the panel is never latched off, whatever the keyboard says
			touchpad = touchpadAt(e.run)
			// a manual `archangel mon screen on|off` (or a layout preset) latches an
			// override; without one the panel follows the keyboard (mon.rules)
			want := readOr(filepath.Join(e.state, "archangel/screen-override"), "")
			if want != "on" && want != "off" {
				want = "on"
				for _, r := range e.conf().Mon.Rules {
					if v, pr, ok := strings.Cut(r.WhileUSB, ":"); ok && r.Off == p[1] && usbPresent(e.root, v, pr) {
						want = "off"
					}
				}
			}
			bottomOff = want == "off" && !touchpad

			mode := readOr(filepath.Join(e.run, "archangel/mode"), "stacked")
			rotTable := e.conf().Mon.Rotation
			rot, ok := rotTable[readOr(filepath.Join(e.run, "archangel/rotation"), "normal")]
			if !ok {
				rot = rotTable["normal"]
			}
			if rot.Transform != "" && rot.Transform != "0" {
				top.transform, bottom.transform = rot.Transform, rot.Transform
				if rot.Top != "" {
					top.pos = rot.Top
				}
				if rot.Bottom != "" {
					bottom.pos = rot.Bottom
				}
			} else {
				top.transform, bottom.transform = "0", "0"
			}
			if mode == "mirror-flip" {
				top.transform = "2" // tent mode: the top panel faces whoever sits across
			}
			if mode == "mirror" || mode == "mirror-flip" {
				bottom.mirror = p[0]
			}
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

	// Touchpad mode, after powersave (which would set the refresh): no mirror,
	// 60Hz, and parked far below the layout where the pointer cannot reach it.
	if touchpad {
		b := rules[bottomConn]
		b.mirror = ""
		b.transform = "0" // the touch area is drawn on the raw panel
		if i := strings.Index(b.mode, "@"); i >= 0 {
			b.mode = b.mode[:i] + "@60"
		}
		b.pos = "0x10000"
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
		if (bottomOff && o.conn == bottomConn) || (clamshell && strings.HasPrefix(o.conn, "eDP")) {
			r = monRule{output: o.conn, disabled: true}
		}
		out = append(out, r)
	}
	return out, outs, profile
}

// isNumber: plain decimals only. ParseFloat also takes nan, inf, hex and
// exponents, which a corrupt saved layout would have printed into the Lua.
var numberRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func isNumber(s string) bool { return numberRe.MatchString(strings.TrimSpace(s)) }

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
const hyprOK = "-- archangel mon conf: ok"

// writeMonMap records connector -> identity for archangel mon save|scale
// and the LCARS shell, so there is one EDID parser, not two.
func writeMonMap(e monEnv, outs []monOutput, profile string) {
	var b strings.Builder
	fmt.Fprintf(&b, "profile %s\n", profile)
	for _, o := range outs {
		fmt.Fprintf(&b, "%s %s\n", o.conn, o.id)
	}
	// tmp + rename: the shell reads this file and must never see it half-written
	file := filepath.Join(e.run, "hypr-monitors")
	if os.WriteFile(file+".tmp", []byte(b.String()), 0644) == nil {
		os.Rename(file+".tmp", file)
	}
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
