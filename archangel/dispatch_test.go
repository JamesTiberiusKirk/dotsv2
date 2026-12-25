package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

// Run the test binary as the real program: ARCHANGEL_AS_MAIN=1 plus the
// command line after the binary name. Used to check stdout and exit codes of
// the real main without building anything.
func TestMain(m *testing.M) {
	if os.Getenv("ARCHANGEL_AS_MAIN") == "1" {
		os.Exit(run(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runMain(t *testing.T, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), append([]string{"ARCHANGEL_AS_MAIN=1"}, env...)...)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	code = 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return o.String(), e.String(), code
}

// a sandbox: config dir for host "h", state and runtime dirs, no daemon
func sandbox(t *testing.T, hostYaml string) (env []string) {
	t.Helper()
	d := t.TempDir()
	os.MkdirAll(d+"/cfg/archangel", 0755)
	if hostYaml != "" {
		writeCfg(t, d+"/cfg/archangel", "h.yaml", hostYaml)
	}
	os.MkdirAll(d+"/state", 0755)
	os.MkdirAll(d+"/run", 0755)
	return []string{"XDG_CONFIG_HOME=" + d + "/cfg", "XDG_STATE_HOME=" + d + "/state",
		"XDG_RUNTIME_DIR=" + d + "/run", "HOSTNAME=h"}
}

// Swap every route's fn for a recorder; restore afterwards.
func recordRoutes(t *testing.T) *[]string {
	t.Helper()
	var got []string
	saved := map[string]func([]string) error{}
	for k, r := range routes {
		saved[k] = r.fn
		k := k
		r.fn = func(a []string) error { got = append(got, k+"|"+strings.Join(a, " ")); return nil }
	}
	t.Cleanup(func() {
		for k, f := range saved {
			routes[k].fn = f
		}
		setCfg(nil)
	})
	return &got
}

func setSandboxEnv(t *testing.T, env []string) {
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
}

// Every line of the command tree reaches its handler with the right words.
func TestDispatchTree(t *testing.T) {
	setSandboxEnv(t, sandbox(t, "input:\n  duo_kbd: {enabled: true, vendor: \"0b05\", product: \"1bf2\", product_bt: \"1bf3\"}\n"))
	got := recordRoutes(t)
	cases := []struct{ line, want string }{
		{"watch", "watch|"},
		{"status", "status|"},
		{"mon conf", "mon conf|"},
		{"mon conf --hypr", "mon conf|--hypr"},
		{"mon apply", "mon apply|"},
		{"mon apply --settle", "mon apply|--settle"},
		{"mon save", "mon save|"},
		{"mon scale DP-1 1.25", "mon scale|DP-1 1.25"},
		{"mon dpms on", "mon dpms|on"},
		{"mon dpms off", "mon dpms|off"},
		{"mon dpms status", "mon dpms|status"},
		{"mon input status", "mon input|status"},
		{"mon input here", "mon input|here"},
		{"mon input next", "mon input|next"},
		{"mon input DP-1 binstar", "mon input|DP-1 binstar"},
		{"mon input all deathstar", "mon input|all deathstar"},
		{"mon bright up", "mon bright|up"},
		{"mon bright down", "mon bright|down"},
		{"mon bright set 80 DP-1", "mon bright|set 80 DP-1"},
		{"mon bright set 50 top", "mon bright|set 50 top"},
		{"mon bright get", "mon bright|get"},
		{"mon bright ext", "mon bright|ext"},
		{"mon bright refresh", "mon bright|refresh"},
		{"mon bright sync on", "mon bright|sync on"},
		{"mon bright sync status", "mon bright|sync status"},
		{"mon screen on", "mon screen|on"},
		{"mon screen toggle", "mon screen|toggle"},
		{"mon screen auto", "mon screen|auto"},
		{"mon screen status", "mon screen|status"},
		{"mon layout stacked", "mon layout|stacked"},
		{"mon layout top-only", "mon layout|top-only"},
		{"mon rotate auto", "mon rotate|auto"},
		{"mon rotate left-up", "mon rotate|left-up"},
		{"mon autorotate on", "mon autorotate|on"},
		{"mon autorotate status", "mon autorotate|status"},
		{"mon orientation", "mon orientation|"},
		{"mon touchpad on", "mon touchpad|on"},
		{"mon touchpad off", "mon touchpad|off"},
		{"mon touchpad status", "mon touchpad|status"},
		{"input kbd handshake", "input kbd|handshake"},
		{"input kbd backlight 2", "input kbd|backlight 2"},
	}
	for _, c := range cases {
		t.Run(c.line, func(t *testing.T) {
			*got = nil
			if code := run(strings.Fields(c.line)); code != 0 {
				t.Fatalf("exit %d", code)
			}
			if len(*got) != 1 || (*got)[0] != c.want {
				t.Fatalf("reached %v, want %q", *got, c.want)
			}
		})
	}
}

// The old spellings are gone: usage and exit 2, and nothing runs.
func TestDispatchRemovedSpellings(t *testing.T) {
	setSandboxEnv(t, sandbox(t, ""))
	got := recordRoutes(t)
	for _, line := range []string{
		"brightness up", "brightness set 50 DP-1", "screen on", "kbd backlight 1", "kbd handshake",
		"layout stacked", "rotate auto", "autorotate on", "orientation", "bogus", "",
	} {
		_, stderr, code := runMain(t, nil, strings.Fields(line)...)
		if code != 2 || !strings.Contains(stderr, "usage: archangel") {
			t.Errorf("%q: exit %d, stderr %q", line, code, stderr)
		}
		if code2 := run(strings.Fields(line)); code2 != 2 {
			t.Errorf("%q: run gave %d", line, code2)
		}
	}
	if len(*got) != 0 {
		t.Errorf("handlers ran: %v", *got)
	}
}

func TestDispatchUnknownSubcommand(t *testing.T) {
	setSandboxEnv(t, sandbox(t, ""))
	recordRoutes(t)
	for _, line := range []string{"mon", "mon frob", "input", "input frob", "mon dpmss on"} {
		_, stderr, code := runMain(t, nil, strings.Fields(line)...)
		if code != 1 || strings.Count(strings.TrimSpace(stderr), "\n") != 0 || !strings.Contains(stderr, "unknown command") {
			t.Errorf("%q: exit %d, stderr %q", line, code, stderr)
		}
	}
}

// Same commands as before poke the daemon, under their new names.
func TestDispatchNotifySet(t *testing.T) {
	var got []string
	for k, r := range routes {
		if r.notify {
			got = append(got, k)
		}
	}
	want := []string{"input kbd", "mon autorotate", "mon bright", "mon input", "mon layout", "mon rotate", "mon screen", "mon touchpad"}
	sortStrings(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("notify routes %v, want %v", got, want)
	}
}

func sortStrings(s []string) {
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

// input commands on a host without the input section: one line, exit 1, no handler.
func TestInputCommandsNeedInputSection(t *testing.T) {
	setSandboxEnv(t, sandbox(t, "mon:\n"))
	got := recordRoutes(t)
	for _, line := range []string{"input kbd handshake", "input kbd backlight 1"} {
		_, stderr, code := runMain(t, nil, strings.Fields(line)...)
		if code != 1 || strings.Count(strings.TrimSpace(stderr), "\n") != 0 || !strings.Contains(stderr, "no input section") {
			t.Errorf("%q: exit %d, stderr %q", line, code, stderr)
		}
	}
	if code := run([]string{"input", "kbd", "handshake"}); code != 1 || len(*got) != 0 {
		t.Errorf("handler reached: code %d, %v", code, *got)
	}
}

// Config errors: mon conf prints nothing on stdout and fails (so the Hyprland
// shim falls back to monitors-legacy.lua). Every other command warns, naming
// the file and line, and runs on the built-in defaults.
func TestConfigErrorCLI(t *testing.T) {
	env := sandbox(t, "mon:\n  bogus: 1\n")
	for _, args := range [][]string{{"mon", "conf"}, {"mon", "conf", "--hypr"}} {
		stdout, stderr, code := runMain(t, env, args...)
		if code == 0 || stdout != "" {
			t.Errorf("%v: exit %d, stdout %q", args, code, stdout)
		}
		if !strings.Contains(stderr, "h.yaml") || !strings.Contains(stderr, "line") {
			t.Errorf("%v: stderr should name file and line: %q", args, stderr)
		}
	}
	stdout, stderr, code := runMain(t, env, "mon", "dpms", "status")
	if code != 0 || strings.TrimSpace(stdout) != "on" {
		t.Errorf("mon dpms status must still work on defaults: exit %d, stdout %q", code, stdout)
	}
	if !strings.Contains(stderr, "h.yaml") || !strings.Contains(stderr, "built-in defaults") {
		t.Errorf("mon dpms status: stderr should warn and name the file: %q", stderr)
	}
}

// The daemon carries on with the built-in defaults and tells the user once.
func TestConfigErrorDaemonCarriesOn(t *testing.T) {
	setSandboxEnv(t, sandbox(t, "mon:\n  bogus: 1\n"))
	defer setCfg(nil)
	var title, body string
	n := 0
	old := notifyCritical
	notifyCritical = func(t, b string) { title, body, n = t, b, n+1 }
	defer func() { notifyCritical = old }()

	if err := bootConfig(cfgDir(), "h", true, false); err != nil {
		t.Fatalf("daemon must not fail: %v", err)
	}
	if n != 1 || !strings.Contains(title+body, "h.yaml") || !strings.Contains(body, "line") {
		t.Errorf("notify: %d times, %q %q", n, title, body)
	}
	c := cfg()
	if !c.Has("mon") || c.Has("input") || c.Mon.Brightness != (CfgBrightness{5, 1, 5}) {
		t.Errorf("not the defaults: %+v", c)
	}
	// mon conf with the same file fails instead, and notifies nobody
	if err := bootConfig(cfgDir(), "h", false, true); err == nil || n != 1 {
		t.Errorf("mon conf: err %v, notify count %d", err, n)
	}
}

// A host with no yaml behaves like deathstar did: no Duo block, clamshell still
// applies. (binstar's yaml reproducing every Duo case is covered by
// TestMonConfMatchesLegacyLua, which loads the repo's real files by hostname.)
func TestMonRulesNoConfig(t *testing.T) {
	c, err := loadConfig(t.TempDir(), "nowhere")
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(t, "nowhere")
	m.env.cfg = c
	m.connector("eDP-1", "connected", nil)
	m.connector("eDP-2", "connected", nil)
	m.connector("DP-1", "connected", nil)
	m.usb(1, "0b05", "1bf2")
	m.write(m.env.run+"/archangel/rotation", "left-up")
	m.write(m.env.run+"/archangel/mode", "mirror")
	m.lid("open")
	rules, _, _ := monRules(m.env)
	for _, r := range rules {
		if r.disabled || r.mirror != "" || r.transform != "0" {
			t.Errorf("Duo block ran without mon.panels: %+v", r)
		}
	}
	m.lid("closed")
	rules, _, _ = monRules(m.env)
	for _, r := range rules {
		if want := strings.HasPrefix(r.output, "eDP"); r.disabled != want {
			t.Errorf("clamshell: %s disabled=%v", r.output, r.disabled)
		}
	}
}

// With the input section off, the daemon's start path does no keyboard work:
// no sleep watcher, no handshake, no reader, no backlight file.
func TestKbdBootOff(t *testing.T) {
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var sleep, dock, kbd atomic.Int32
	oldS, oldD, oldK := startSleepWatch, applyDockFn, applyKbdFn
	startSleepWatch = func() { sleep.Add(1) }
	applyDockFn = func(bool) { dock.Add(1) }
	applyKbdFn = func(bool) { kbd.Add(1) }
	defer func() { startSleepWatch, applyDockFn, applyKbdFn = oldS, oldD, oldK }()

	c, err := loadConfig(t.TempDir(), "nohost")
	if err != nil {
		t.Fatal(err)
	}
	setCfg(c)
	defer setCfg(nil)
	if c.InputOn() {
		t.Fatal("input should be off")
	}
	if d, k := kbdBoot(c.InputOn()); d || k {
		t.Error("reported a keyboard")
	}
	if sleep.Load()+dock.Load()+kbd.Load() != 0 {
		t.Errorf("keyboard work started: sleep %d dock %d kbd %d", sleep.Load(), dock.Load(), kbd.Load())
	}
	// the real applyKbd must not start the reader nor touch files either
	if readerRunning.Load() {
		t.Error("key reader running")
	}
	if _, err := os.Stat(kbdLevelPath()); err == nil {
		t.Error("backlight runtime file exists")
	}
	if ents, _ := os.ReadDir(rt); len(ents) != 0 {
		t.Errorf("runtime dir not empty: %v", ents)
	}
	// published state carries constants and reads nothing
	publish()
	if b, _ := os.ReadFile(statePublishPath()); !strings.Contains(string(b), "docked off\nkbdlevel 0\n") {
		t.Errorf("state: %q", b)
	}
	if _, err := os.Stat(kbdLevelPath()); err == nil {
		t.Error("publish created the backlight file")
	}

	// and with the section on, the same call does the work
	on, err := loadConfig("../.config/archangel", "binstar")
	if err != nil {
		t.Fatal(err)
	}
	setCfg(on)
	kbdBoot(on.InputOn())
	if sleep.Load() != 1 || dock.Load() != 1 || kbd.Load() != 1 {
		t.Errorf("input on: sleep %d dock %d kbd %d, want 1 each", sleep.Load(), dock.Load(), kbd.Load())
	}
}

// autorotate needs mon.autorotate in the config; without it `on` is an error
// and the daemon never counts as following.
func TestAutorotateNeedsConfig(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	defer setCfg(nil)
	c, _ := loadConfig(t.TempDir(), "x")
	setCfg(c)
	if err := autoRotateCmd("on"); err == nil || !strings.Contains(err.Error(), "mon.autorotate") {
		t.Errorf("want a clear error, got %v", err)
	}
	if autoRotate() {
		t.Error("following without config")
	}
	stateWrite("autorotate", "on") // a stale state file from an older run
	if autoRotate() {
		t.Error("state file alone must not enable following")
	}
	c.Mon.Autorotate = true
	if err := autoRotateCmd("on"); err != nil || !autoRotate() {
		t.Errorf("with config: %v, following=%v", err, autoRotate())
	}
}

// The old command spellings must not be invoked anywhere in the repo. Matches
// invocations (`archangel kbd ...`, "archangel" + " rotate ..."), not prose.
func TestNoOldCommandSpellings(t *testing.T) {
	words := `(?:brightness|kbd|screen|layout|rotate|autorotate|orientation)\b`
	old := regexp.MustCompile(`archangel["']?[ \t]+` + words + `|archangel[ \t]*\+[ \t]*["'][ \t]*` + words)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	allowed := func(rel string) bool {
		base := filepath.Base(rel)
		switch {
		case rel == "todo.md", rel == "archangel/dispatch_test.go",
			rel == ".config/hypr/monitors-legacy.lua": // frozen reference for the parity tests
			return true
		case strings.HasPrefix(base, "plan-") && strings.HasSuffix(base, ".md") && !strings.Contains(rel, "/"):
			return true
		case strings.HasPrefix(rel, "hosts/") && strings.HasSuffix(rel, ".md"):
			return true
		}
		return false
	}
	scanned := 0
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if allowed(rel) || !d.Type().IsRegular() {
			return nil
		}
		if fi, err := d.Info(); err != nil || fi.Size() > 2<<20 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
			return nil
		}
		scanned++
		for i, line := range strings.Split(string(b), "\n") {
			if old.MatchString(line) {
				t.Errorf("%s:%d: old command spelling: %s", rel, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if scanned < 50 {
		t.Errorf("only scanned %d files: is the walk root right?", scanned)
	}
}
