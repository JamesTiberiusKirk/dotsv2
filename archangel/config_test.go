package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeCfg(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustLoad(t *testing.T, dir, host string) *Config {
	t.Helper()
	c, err := loadConfig(dir, host)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestConfigNoFiles(t *testing.T) {
	c := mustLoad(t, t.TempDir(), "x")
	if !c.Has("mon") || c.Has("input") {
		t.Fatalf("want only mon on, got %v", c.on)
	}
	if c.Mon.Brightness != (CfgBrightness{5, 1, 5}) || len(c.Mon.Defaults) != 0 {
		t.Fatalf("bad defaults: %+v", c.Mon)
	}
}

func TestConfigCommonOnlyAndHostOnly(t *testing.T) {
	d := t.TempDir()
	writeCfg(t, d, "common.yaml", "mon:\n  autorotate: true\n")
	c := mustLoad(t, d, "h")
	if !c.Mon.Autorotate || c.Has("input") {
		t.Fatalf("common only: %+v %v", c.Mon, c.on)
	}
	d = t.TempDir()
	writeCfg(t, d, "h.yaml", "input:\n  duo_kbd: {enabled: true}\n")
	c = mustLoad(t, d, "h")
	if !c.Input.DuoKbd.Enabled || !c.Has("input") || c.Has("mon") {
		t.Fatalf("host only: %+v %v", c.Input, c.on)
	}
}

func TestConfigMerge(t *testing.T) {
	d := t.TempDir()
	writeCfg(t, d, "common.yaml", `
mon:
  panels: [a, b]
  autorotate: true
  defaults:
    eDP-1: {mode: preferred, position: "0x0", scale: "1"}
    DP-1: {mode: preferred, position: auto, scale: "1"}
`)
	writeCfg(t, d, "h.yaml", `
mon:
  panels: [c]
  autorotate: false
  defaults:
    eDP-1: {scale: "2"}
`)
	c := mustLoad(t, d, "h")
	if !reflect.DeepEqual(c.Mon.Panels, []string{"c"}) {
		t.Errorf("list not replaced: %v", c.Mon.Panels)
	}
	if c.Mon.Autorotate {
		t.Error("scalar not overridden")
	}
	if got := c.Mon.Defaults["eDP-1"]; got != (CfgOutput{"preferred", "0x0", "2"}) {
		t.Errorf("map not merged by key: %+v", got)
	}
	if _, ok := c.Mon.Defaults["DP-1"]; !ok {
		t.Error("common-only key lost")
	}
}

func TestConfigEmptySection(t *testing.T) {
	d := t.TempDir()
	writeCfg(t, d, "common.yaml", "mon:\n  autorotate: true\n")
	writeCfg(t, d, "h.yaml", "input:\nmon:\n")
	c := mustLoad(t, d, "h")
	if !c.Has("input") || !c.Has("mon") || c.Has("other") {
		t.Fatalf("presence wrong: %v", c.on)
	}
	if !c.Mon.Autorotate {
		t.Error("empty host section wiped common")
	}
}

func TestConfigErrors(t *testing.T) {
	cases := []struct{ name, common, host, want string }{
		{"broken yaml", "mon: [", "", "common.yaml"},
		{"unknown key in common", "mon:\n  autorotat: true\n", "", "common.yaml"},
		{"unknown key in host", "mon:\n  autorotate: true\n", "mon:\n  bogus: 1\n", "h.yaml"},
		{"wrong type", "", "mon:\n  autorotate: [1]\n", "h.yaml"},
		{"wrong type int", "mon:\n  brightness: {step: lots}\n", "", "common.yaml"},
	}
	for _, tc := range cases {
		d := t.TempDir()
		if tc.common != "" {
			writeCfg(t, d, "common.yaml", tc.common)
		}
		if tc.host != "" {
			writeCfg(t, d, "h.yaml", tc.host)
		}
		_, err := loadConfig(d, "h")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error naming %s, got %v", tc.name, tc.want, err)
		}
		if err != nil && !strings.Contains(err.Error(), "line") {
			t.Errorf("%s: no line in %v", tc.name, err)
		}
	}
	// the file a bad key is NOT in must not be blamed
	d := t.TempDir()
	writeCfg(t, d, "common.yaml", "mon:\n  autorotate: true\n")
	writeCfg(t, d, "h.yaml", "mon:\n  bogus: 1\n")
	if _, err := loadConfig(d, "h"); err == nil || strings.Contains(err.Error(), "common.yaml") {
		t.Errorf("blamed wrong file: %v", err)
	}
}

func TestConfigHexStrings(t *testing.T) {
	// unquoted and quoted must both come back as the text written
	for _, body := range []string{
		"mon:\n  defaults:\n    a: {position: 0x0, scale: 1.50}\n    b: {position: 0x1200}\n",
		"mon:\n  defaults:\n    a: {position: \"0x0\", scale: \"1.50\"}\n    b: {position: \"0x1200\"}\n",
	} {
		d := t.TempDir()
		writeCfg(t, d, "common.yaml", body)
		c := mustLoad(t, d, "h")
		if c.Mon.Defaults["a"].Position != "0x0" || c.Mon.Defaults["b"].Position != "0x1200" ||
			c.Mon.Defaults["a"].Scale != "1.50" {
			t.Errorf("not kept as text: %+v", c.Mon.Defaults)
		}
	}
}

func realCfgDir() string { return filepath.Join("..", ".config", "archangel") }

// What the Go tables held before the config replaced them. The yaml files in
// .config/archangel must keep producing exactly these (monitors-legacy.lua
// still has its own copy, and the parity tests in monconf_test.go compare
// against it).
func TestConfigRealFilesMatchOldTables(t *testing.T) {
	type out struct{ mode, pos, scale string }
	oldDefaults := map[string]map[string]out{
		"binstar": {
			"eDP-1": {"2880x1800@120", "0x0", "1.5"},
			"eDP-2": {"2880x1800@120", "0x1200", "1.5"},
		},
		"dellstar": {
			"eDP-1": {"preferred", "0x0", "1"},
		},
		"legion": {
			"eDP-1":   {"preferred", "-1920x0", "1"},
			"DVI-I-1": {"preferred", "0x0", "1"},
			"DVI-I-2": {"preferred", "2560x0", "1"},
		},
	}
	for host, want := range oldDefaults {
		c := mustLoad(t, realCfgDir(), host)
		if len(c.Mon.Defaults) != len(want) {
			t.Errorf("%s: %d defaults, want %d", host, len(c.Mon.Defaults), len(want))
		}
		for conn, r := range want {
			if got := c.Mon.Defaults[conn]; got != (CfgOutput{r.mode, r.pos, r.scale}) {
				t.Errorf("%s %s: got %+v want %+v", host, conn, got, r)
			}
		}
	}

	c := mustLoad(t, realCfgDir(), "binstar")
	if !c.Has("mon") || !c.Has("input") {
		t.Errorf("binstar sections: %v", c.on)
	}
	oldRotation := map[string]CfgRotation{
		"normal":    {Transform: "0"},
		"bottom-up": {"2", "0x1200", "0x0"},
		"left-up":   {"1", "1200x0", "0x0"},
		"right-up":  {"3", "0x0", "1200x0"},
	}
	if len(c.Mon.Rotation) != len(oldRotation) {
		t.Errorf("rotation: %d entries, want %d", len(c.Mon.Rotation), len(oldRotation))
	}
	for name, r := range oldRotation {
		if got := c.Mon.Rotation[name]; got != r {
			t.Errorf("rotation %s: got %+v want %+v", name, got, r)
		}
	}
	k := c.Input.DuoKbd
	if !k.Enabled || k.Vendor != "0b05" || k.Product != "1bf2" || k.ProductBT != "1bf3" {
		t.Errorf("duo kbd: %+v", k)
	}
	if !reflect.DeepEqual(c.Mon.Panels, []string{"eDP-1", "eDP-2"}) || !c.Mon.Autorotate ||
		!reflect.DeepEqual(c.Mon.Rules, []CfgRule{{Off: "eDP-2", WhileUSB: "0b05:1bf2"}}) {
		t.Errorf("panels/rules/autorotate: %+v", c.Mon)
	}
	// the old bstep: 5% steps, 1% steps at or below 5, never fully off
	oldBstep := func(pct int, up bool) int {
		if up {
			if pct < 5 {
				return pct + 1
			}
			return pct + 5
		}
		if pct <= 5 {
			return pct - 1
		}
		return pct - 5
	}
	for pct := 1; pct <= 100; pct++ {
		for _, up := range []bool{true, false} {
			if got, want := c.Mon.Brightness.Next(pct, up), oldBstep(pct, up); got != want {
				t.Fatalf("bstep(%d,%v): config %d, old code %d", pct, up, got, want)
			}
		}
	}

	// no host file: mon on, input off, no defaults
	c = mustLoad(t, realCfgDir(), "deathstar")
	if !c.Has("mon") || c.Has("input") || len(c.Mon.Defaults) != 0 {
		t.Errorf("deathstar: %v %+v", c.on, c.Mon.Defaults)
	}
	if c.Mon.Brightness != (CfgBrightness{5, 1, 5}) {
		t.Errorf("deathstar brightness: %+v", c.Mon.Brightness)
	}
	for _, h := range []string{"dellstar", "legion"} {
		if c := mustLoad(t, realCfgDir(), h); c.Has("input") || !c.Has("mon") {
			t.Errorf("%s sections: %v", h, c.on)
		}
	}
}

func TestCfgHostname(t *testing.T) {
	t.Setenv("HOSTNAME", "boxy")
	if cfgHostname() != "boxy" {
		t.Error("env ignored")
	}
	t.Setenv("HOSTNAME", "")
	if cfgHostname() == "" {
		t.Error("empty hostname")
	}
}

// The daemon follows config edits; a file that does not parse changes nothing.
func TestCfgFollow(t *testing.T) {
	d := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", d)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOSTNAME", "h")
	t.Setenv("PATH", t.TempDir()) // no notify-send
	dir := filepath.Join(d, "archangel")
	os.MkdirAll(dir, 0o755)
	writeCfg(t, dir, "common.yaml", "mon:\n  brightness:\n    step: 7\n")
	setCfg(mustLoad(t, dir, "h"))
	t.Cleanup(func() { setCfg(nil) })
	stamp := cfgMtimes()
	if cfgFollow(stamp) != stamp {
		t.Error("nothing changed, yet the stamp moved")
	}
	writeCfg(t, dir, "h.yaml", "mon:\n  brightness:\n    step: 9\n")
	stamp = cfgFollow(stamp)
	if cfg().Mon.Brightness.Step != 9 {
		t.Errorf("not reloaded: step %d", cfg().Mon.Brightness.Step)
	}
	writeCfg(t, dir, "h.yaml", "mon:\n  nonsense: 1\n")
	if next := cfgFollow(stamp); next == stamp || cfg().Mon.Brightness.Step != 9 {
		t.Errorf("a broken file must keep the running config: step %d", cfg().Mon.Brightness.Step)
	}
}

func TestIsNumber(t *testing.T) {
	for s, want := range map[string]bool{"1": true, "1.25": true, " 2 ": true, "-1": true, "nan": false, "inf": false, "0x10": false, "1e3": false, "": false, "1.": false} {
		if isNumber(s) != want {
			t.Errorf("isNumber(%q) = %v", s, !want)
		}
	}
}
