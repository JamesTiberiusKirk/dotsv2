package main

// `archangel mon apply|save|scale`: everything the old layout shell script did on the
// monitors.lua path. Layout files are "id,mode,pos,scale,transform" lines under
// $XDG_STATE_HOME/hypr/layouts/<profile> (see monconf.go for who reads them).
//
// save and scale are pure on text: file content + the live monitor list + the
// connector -> identity map in, new file content out. The wrappers gather
// those inputs, take the layouts lock and write. `mon conf` never takes the
// lock, because apply holds it while Hyprland runs the shim, which runs conf.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// hyprMon is the part of `hyprctl monitors -j` the layout code reads.
type hyprMon struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	RefreshRate float64 `json:"refreshRate"`
	X           int     `json:"x"`
	Y           int     `json:"y"`
	Scale       float64 `json:"scale"`
	Transform   int     `json:"transform"`
	Disabled    bool    `json:"disabled"`
	DpmsStatus  *bool   `json:"dpmsStatus"` // nil = key missing, counts as on
}

// liveMonitors asks Hyprland. `all` also lists disabled outputs.
func liveMonitors(all bool) ([]hyprMon, error) {
	args := []string{"monitors", "-j"}
	if all {
		args = []string{"monitors", "all", "-j"}
	}
	out, err := exec.Command("hyprctl", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("hyprctl %s: %w", strings.Join(args, " "), err)
	}
	var mons []hyprMon
	if err := json.Unmarshal(out, &mons); err != nil {
		return nil, fmt.Errorf("hyprctl monitors: %w", err)
	}
	return mons, nil
}

func (m hyprMon) mode() string {
	return fmt.Sprintf("%dx%d@%d", m.Width, m.Height, int(math.Round(m.RefreshRate)))
}
func (m hyprMon) pos() string { return fmt.Sprintf("%dx%d", m.X, m.Y) }
func (m hyprMon) scaleText() string {
	return strconv.FormatFloat(m.Scale, 'f', -1, 64)
}

// layoutLines splits file content into lines, no trailing empty piece.
func layoutLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func joinLines(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return strings.Join(l, "\n") + "\n"
}

// lineOf is the first saved line for an identity, "" if none.
func lineOf(lines []string, id string) string {
	for _, l := range lines {
		if strings.HasPrefix(l, id+",") {
			return l
		}
	}
	return ""
}

// saveLayout records the arrangement, not the moment. Left out on purpose:
// powersave's refresh (the saved mode is kept), and on the built-in panels
// anything archangel owns (rotation, mirroring, power): a panel that is rotated or
// mirrored keeps its previous line, and a dark one is not in live at all.
// Outputs not lit right now (eDP-2 under the keyboard) keep their line too.
// panelsHeld means archangel is rotated or mirroring.
func saveLayout(old string, live []hyprMon, ids map[string]string, ultra, panelsHeld bool) string {
	oldLines := layoutLines(old)
	var out []string
	for _, m := range live {
		id := ids[m.Name]
		if id == "" {
			continue
		}
		prev := lineOf(oldLines, id)
		mode := m.mode()
		if ultra && prev != "" {
			mode = strings.Split(prev, ",")[1]
		}
		tf := strconv.Itoa(m.Transform)
		if strings.HasPrefix(m.Name, "eDP") {
			if panelsHeld {
				if prev != "" {
					out = append(out, prev)
				}
				continue
			}
			tf = "0"
		}
		out = append(out, strings.Join([]string{id, mode, m.pos(), m.scaleText(), tf}, ","))
	}
	// keep what is not lit. The script matched "id," anywhere in the line; the
	// first field is the same thing for every file it ever wrote.
	have := map[string]bool{}
	for _, l := range out {
		have[strings.SplitN(l, ",", 2)[0]] = true
	}
	for _, l := range oldLines {
		if !have[strings.SplitN(l, ",", 2)[0]] {
			out = append(out, l)
		}
	}
	return joinLines(out)
}

// scaleLayout changes one output's scale in the saved layout and shifts
// whatever is attached to it. The two built-in panels are one stacked pair:
// scaling either scales both, or their widths differ and the external beside
// them can only touch one (gap or overlap on the other). An output with no
// saved line yet gets one from live first; one that is dark and never saved is
// skipped. Changes one number, not a snapshot: whatever else is on screen
// (powersave Hz, archangel rotation) stays out of the file.
func scaleLayout(content string, live []hyprMon, ids map[string]string, output, scale string) (string, error) {
	if f, err := strconv.ParseFloat(scale, 64); err != nil || f <= 0 {
		return "", fmt.Errorf("scale: %q is not a positive number", scale)
	}
	if ids[output] == "" {
		return "", fmt.Errorf("no such output: %s", output)
	}
	targets := []string{output}
	if output == "eDP-1" || output == "eDP-2" {
		targets = []string{"eDP-1", "eDP-2"}
	}
	lines := layoutLines(content)
	for _, c := range targets {
		id := ids[c]
		if id == "" {
			continue // the other half of the pair is not plugged in
		}
		if lineOf(lines, id) == "" {
			for _, m := range live {
				if m.Name != c {
					continue
				}
				tf := strconv.Itoa(m.Transform)
				if strings.HasPrefix(c, "eDP") {
					tf = "0"
				}
				lines = append(lines, strings.Join([]string{id, m.mode(), m.pos(), m.scaleText(), tf}, ","))
			}
		}
		if lineOf(lines, id) == "" {
			continue // dark and never saved
		}
		var err error
		if lines, err = shiftScale(lines, id, scale); err != nil {
			return "", err
		}
	}
	return joinLines(lines), nil
}

// shiftScale is the neighbour shift. Rescaling changes the output's logical
// size. Left alone, a gap or an overlap opens and Hyprland's directional moves
// (workspace to monitor l/r) find nothing. So whatever is attached to its
// right edge (touching, rows overlapping), and whatever is attached to that,
// shifts by the width change; same for the bottom edge and the height change.
// Outputs not chained to it stay put, even if they sit further right.
//
// A port of the awk program the old layout shell script used; the test runs that program
// on the same fixtures. Same quirks on purpose: a line's position is rewritten
// as plain "XxY" even when it does not move, and the sizes come from the file's
// own mode and scale, not from the compositor.
func shiftScale(lines []string, id, scale string) ([]string, error) {
	s, _ := strconv.ParseFloat(scale, 64)
	type box struct{ x, y, w, h int }
	n := len(lines)
	f := make([][]string, n)
	b := make([]box, n)
	geo := make([]bool, n) // a layout line; anything else is left alone
	k, dx, dy := -1, 0, 0
	round := func(v float64) int { return int(v + 0.5) }
	for i, l := range lines {
		f[i] = strings.Split(l, ",")
		if len(f[i]) < 4 {
			continue
		}
		geo[i] = true
		sc := num(f[i][3])
		if sc <= 0 {
			return nil, fmt.Errorf("saved line %q has scale %q", l, f[i][3])
		}
		mode := strings.FieldsFunc(f[i][1], func(r rune) bool { return r == 'x' || r == '@' })
		w, h := 0.0, 0.0
		if len(mode) >= 2 {
			w, h = num(mode[0]), num(mode[1])
		}
		tf := 0.0 // the transform column is optional (monRules accepts 4 fields)
		if len(f[i]) > 4 {
			tf = num(f[i][4])
		}
		if math.Mod(tf, 2) != 0 { // 90/270: logical size swaps
			w, h = h, w
		}
		pos := strings.SplitN(f[i][2], "x", 2)
		b[i].x = int(num(pos[0]))
		if len(pos) > 1 {
			b[i].y = int(num(pos[1]))
		}
		b[i].w, b[i].h = round(w/sc), round(h/sc)
		if f[i][0] == id {
			k = i
			dx, dy = round(w/s)-b[i].w, round(h/s)-b[i].h
		}
	}
	if k < 0 {
		return lines, nil
	}
	mx, my := make([]bool, n), make([]bool, n)
	mx[k], my[k] = true, true
	for grew := true; grew; {
		grew = false
		for i := range b {
			for j := range b {
				if !geo[i] || !geo[j] {
					continue
				}
				if !mx[i] && mx[j] && b[i].x == b[j].x+b[j].w && b[i].y < b[j].y+b[j].h && b[j].y < b[i].y+b[i].h {
					mx[i], grew = true, true
				}
				if !my[i] && my[j] && b[i].y == b[j].y+b[j].h && b[i].x < b[j].x+b[j].w && b[j].x < b[i].x+b[i].w {
					my[i], grew = true, true
				}
			}
		}
	}
	out := make([]string, n)
	for i := range lines {
		if !geo[i] {
			out[i] = lines[i]
			continue
		}
		if i == k {
			f[i][3] = scale
		} else {
			x, y := b[i].x, b[i].y
			if mx[i] {
				x += dx
			}
			if my[i] {
				y += dy
			}
			f[i][2] = fmt.Sprintf("%dx%d", x, y)
		}
		out[i] = strings.Join(f[i], ",")
	}
	return out, nil
}

// num is awk's idea of a number: the leading numeric part, else 0.
func num(s string) float64 {
	s = strings.TrimSpace(s)
	for end := len(s); end > 0; end-- {
		if v, err := strconv.ParseFloat(s[:end], 64); err == nil {
			return v
		}
	}
	return 0
}

// ---- wrappers ----

// layoutsDir is where saved layouts and their lock live.
func layoutsDir(e monEnv) string { return filepath.Join(e.state, "hypr/layouts") }

// lockLayouts serialises every writer: the hotplug watcher, idle's on-resume
// call, base.lua at startup, the scale pills and the menu's save can all land
// at once, and two interleaved applies leave the outputs half-moved. Close the
// returned file to release.
func lockLayouts(e monEnv) (*os.File, error) {
	if err := os.MkdirAll(layoutsDir(e), 0755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(layoutsDir(e), ".lock"), os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// layoutState is what save and scale need besides the live list: the file for
// this monitor set and the connector -> identity map. The map is refreshed on
// disk too (the lua dry run used to do that), the LCARS shell reads it.
func layoutState(e monEnv) (file string, ids map[string]string, err error) {
	outs := monOutputs(e)
	profile := monProfile(outs)
	if profile == "" {
		return "", nil, fmt.Errorf("no connected outputs")
	}
	writeMonMap(e, outs, profile)
	ids = map[string]string{}
	for _, o := range outs {
		ids[o.conn] = o.id
	}
	return filepath.Join(layoutsDir(e), profile), ids, nil
}

func writeLayout(file, content string) error {
	if err := os.WriteFile(file+".tmp", []byte(content), 0644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// applyLoud re-runs monitors.lua inside Hyprland. monitors.lua is the single
// point of failure for every screen: say so loudly. The caller holds the lock.
func applyLoud() error {
	err := applyMonitors()
	if err != nil {
		logf("error: monitors.lua: %v", err)
		exec.Command("notify-send", "-u", "critical", "monitors.lua", err.Error()).Run()
	}
	return err
}

// monApply is applyLoud under the layouts lock.
func monApply(e monEnv) error {
	lock, err := lockLayouts(e)
	if err != nil {
		return err
	}
	defer lock.Close()
	return applyLoud()
}

func monSave(e monEnv) error {
	lock, err := lockLayouts(e)
	if err != nil {
		return err
	}
	defer lock.Close()
	file, ids, err := layoutState(e)
	if err != nil {
		return err
	}
	live, err := liveMonitors(false)
	if err != nil {
		return err
	}
	old, _ := os.ReadFile(file)
	// a missing or empty state file means normal, as in monRules
	held := readOr(filepath.Join(e.run, "archangel/rotation"), "normal") != "normal" ||
		readOr(filepath.Join(e.run, "archangel/mode"), "stacked") != "stacked" ||
		touchpadAt(e.run)
	ultra := readOr(filepath.Join(e.run, "ultrasave"), "") == "1"
	if err := writeLayout(file, saveLayout(string(old), live, ids, ultra, held)); err != nil {
		return err
	}
	fmt.Println("saved", file)
	return nil
}

func monScale(e monEnv, output, scale string) error {
	lock, err := lockLayouts(e)
	if err != nil {
		return err
	}
	defer lock.Close()
	file, ids, err := layoutState(e)
	if err != nil {
		return err
	}
	live, err := liveMonitors(false)
	if err != nil {
		return err
	}
	// touchpad mode parks the bottom panel far off: its scale is not a layout fact
	if p := e.conf().Mon.Panels; len(p) == 2 && touchpadAt(e.run) {
		live = slices.DeleteFunc(live, func(m hyprMon) bool { return m.Name == p[1] })
	}
	old, _ := os.ReadFile(file)
	content, err := scaleLayout(string(old), live, ids, output, scale)
	if err != nil {
		return err
	}
	if err := writeLayout(file, content); err != nil {
		return err
	}
	// still holding the lock, as the script did; apply must not take it again
	return applyLoud()
}
